package system

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
)

// The web interface is the source of the personal system accounts: a web
// administrator with system access has an OpenBSD account with the same
// password hash and the stored SSH keys. gatectl writes the account.

// accountRow is one web user on the accounts page.
type accountRow struct {
	User     store.User
	Access   bool
	Keys     []keyRow
	Present  bool // a managed system account exists
	Existing bool // a managed account without system access, e.g. from the installer
	// SystemKeys are keys of the system account that are not stored here,
	// e.g. from the installer. The next synchronisation would remove them.
	SystemKeys []string
}

// keyRow is a stored key and whether the system account carries it.
type keyRow struct {
	store.SSHKey
	OnSystem bool
}

type accountsView struct {
	Rows     []accountRow
	Orphans  []string // managed system accounts without system access
	Unlinked []string // managed accounts named like a web administrator without system access
	Error    string
	ErrorKey string
	Message  string
}

// wanted returns the account gatectl shall write for a user name.
func wanted(ctx context.Context, q store.Queries, name string) (gatectl.Account, error) {
	a := gatectl.Account{Name: name}
	user, err := q.UserByName(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	access, err := q.SystemAccess(ctx, user.ID)
	if err != nil || !access || !user.MayHaveSystemAccount() {
		return a, err
	}
	keys, err := q.SSHKeys(ctx, user.ID)
	if err != nil {
		return a, err
	}
	a.Present, a.Hash = true, user.PasswordHash
	for _, k := range keys {
		a.Keys = append(a.Keys, k.PublicKey)
	}
	return a, nil
}

// managedAccounts reads the managed system accounts from gatectl.
func (p *page) managedAccounts(ctx context.Context, actor string) ([]gatectl.Account, error) {
	response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpState, Actor: actor})
	if err != nil {
		return nil, err
	}
	return response.State.Accounts, nil
}

// sync writes the account of a user name. An account that is neither
// wanted nor present is left alone. It returns what gatectl changed.
func (p *page) sync(r *http.Request, name string) (string, error) {
	db := p.env.Store
	ctx := r.Context()
	a, err := wanted(ctx, db.Q(), name)
	if err != nil {
		return "", err
	}
	actor := webui.CurrentUser(r).Username
	if !a.Present {
		present, err := p.managedAccounts(ctx, actor)
		if err != nil {
			return "", err
		}
		found := false
		for _, m := range present {
			found = found || m.Name == name
		}
		if !found {
			return "", nil
		}
	}
	response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpAccount, Actor: actor, Account: &a})
	return response.Message.String(), err
}

// accountDetails adds what gatectl changed to an audit entry: the
// fingerprints of new and removed keys belong to the record.
func accountDetails(name, done string) string {
	if done == "" {
		return name
	}
	return name + " · " + done
}

// UserChanged keeps the system account in step with the web user.
func (p *page) UserChanged(r *http.Request, username string) error {
	done, err := p.sync(r, username)
	details := accountDetails("sync "+username, done)
	if err != nil {
		details += " · " + err.Error()
		p.env.Logger.Error("system: system account not in step with the web user", "user", username, "error", err)
	}
	if auditErr := p.env.Audit(r, "system.account", details); auditErr != nil {
		p.env.Logger.Error("system: audit entry failed", "error", auditErr)
	}
	return err
}

// bootstrap grants system access to the web administrators that already
// have a managed system account, once, while no grant exists: the
// administrator created by the installer has both.
func (p *page) bootstrap(ctx context.Context) {
	db := p.env.Store
	if n, err := db.Q().CountSystemAccess(ctx); err != nil || n > 0 {
		return
	}
	present, err := p.managedAccounts(ctx, "gateos")
	if err != nil {
		p.env.Logger.Warn("system: managed system accounts not readable", "error", err)
		return
	}
	for _, a := range present {
		user, err := db.Q().UserByName(ctx, a.Name)
		if err != nil || !user.MayHaveSystemAccount() {
			continue
		}
		if err = db.Q().SetSystemAccess(ctx, user.ID, true, time.Now()); err != nil {
			p.env.Logger.Error("system: system access not stored", "user", a.Name, "error", err)
			continue
		}
		// The keys of the installer stay: the next synchronisation writes
		// only the stored keys.
		for _, key := range a.Keys {
			if err = db.Q().AddSSHKey(ctx, user.ID, key, time.Now()); err != nil && !errors.Is(err, store.ErrConflict) {
				p.env.Logger.Error("system: SSH key not stored", "user", a.Name, "error", err)
			}
		}
	}
}

func (p *page) accountRoutes() []accountRoute {
	return []accountRoute{
		{"accounts/grant", "system.account.grant", func(r *http.Request, q store.Queries, user store.User) error {
			if !user.MayHaveSystemAccount() {
				return errors.New("user without a system account")
			}
			return q.SetSystemAccess(r.Context(), user.ID, true, time.Now())
		}, func(r *http.Request, q store.Queries, user store.User) error {
			return q.SetSystemAccess(r.Context(), user.ID, false, time.Now())
		}},
		{"accounts/revoke", "system.account.revoke", func(r *http.Request, q store.Queries, user store.User) error {
			return q.SetSystemAccess(r.Context(), user.ID, false, time.Now())
		}, func(r *http.Request, q store.Queries, user store.User) error {
			return q.SetSystemAccess(r.Context(), user.ID, true, time.Now())
		}},
		// key-add stores one or more keys at once: keys adopted from the
		// system must arrive together, every synchronisation writes only the
		// stored keys.
		{"accounts/key-add", "system.account.key_add", func(r *http.Request, q store.Queries, user store.User) error {
			if err := requireAccess(r, q, user); err != nil {
				return err
			}
			keys, err := postedKeys(r)
			for _, key := range keys {
				if err == nil {
					err = q.AddSSHKey(r.Context(), user.ID, key, time.Now())
				}
			}
			return err
		}, func(r *http.Request, q store.Queries, user store.User) error {
			posted, _ := postedKeys(r)
			drop := map[string]bool{}
			for _, key := range posted {
				drop[key] = true
			}
			keys, err := q.SSHKeys(r.Context(), user.ID)
			for _, k := range keys {
				if drop[k.PublicKey] {
					err = errors.Join(err, q.DeleteSSHKey(r.Context(), user.ID, k.ID))
				}
			}
			return err
		}},
		{"accounts/key-delete", "system.account.key_delete", func(r *http.Request, q store.Queries, user store.User) error {
			id, err := strconv.ParseInt(r.PostFormValue("key_id"), 10, 64)
			if err != nil {
				return err
			}
			return q.DeleteSSHKey(r.Context(), user.ID, id)
		}, nil},
	}
}

// requireAccess refuses keys for a user without system account: they
// would be stored but not written, and the page would show keys that are
// not on the system.
func requireAccess(r *http.Request, q store.Queries, user store.User) error {
	access, err := q.SystemAccess(r.Context(), user.ID)
	if err != nil {
		return err
	}
	if !access || !user.MayHaveSystemAccount() {
		return errNoAccess
	}
	return nil
}

// postedKeys returns the keys of the form field key, at most 32.
func postedKeys(r *http.Request) ([]string, error) {
	var keys []string
	for _, value := range r.PostForm["key"] {
		lines := strings.Split(strings.ReplaceAll(value, "\r", ""), "\n")
		blank := true
		for _, line := range lines {
			key := strings.Join(strings.Fields(line), " ")
			if key == "" || strings.HasPrefix(key, "#") {
				continue
			}
			if len(key) > 16<<10 {
				return nil, errors.New("invalid key")
			}
			blank = false
			keys = append(keys, key)
		}
		if blank {
			return nil, errors.New("invalid key")
		}
	}
	if len(keys) == 0 || len(keys) > 32 {
		return nil, errors.New("invalid key")
	}
	return keys, nil
}

// accountRoute changes the stored state of a user, then writes the system
// account; when gatectl refuses, undo restores the stored state.
type accountRoute struct {
	path   string
	action string
	change func(*http.Request, store.Queries, store.User) error
	undo   func(*http.Request, store.Queries, store.User) error
}

func (p *page) accountChange(w http.ResponseWriter, r *http.Request, route accountRoute) {
	var v accountsView
	defer func() { p.renderAccounts(w, r, v) }()
	if err := p.env.Reauthenticate(r, r.PostFormValue("password")); err != nil {
		v.ErrorKey = webui.ReauthKey(err)
		p.audit(r, route.action, "password check failed")
		return
	}
	db := p.env.Store
	id, err := strconv.ParseInt(r.PostFormValue("user_id"), 10, 64)
	if err != nil {
		v.ErrorKey = "flash.invalid_input"
		return
	}
	ctx := r.Context()
	user, err := db.Q().UserByID(ctx, id)
	if err != nil {
		v.ErrorKey = "flash.invalid_input"
		return
	}
	if err = db.InTx(ctx, func(q store.Queries) error { return route.change(r, q, user) }); err != nil {
		v.ErrorKey = "flash.invalid_input"
		if errors.Is(err, store.ErrConflict) {
			v.ErrorKey = "flash.exists"
		}
		if errors.Is(err, errNoAccess) {
			v.ErrorKey = "system.key_needs_account"
		}
		return
	}
	done, err := p.sync(r, user.Username)
	details := accountDetails(user.Username, done)
	if err != nil {
		v.Error = gatectl.Localize(err, p.env.Pages.Translator(r).Language)
		details += " · " + err.Error()
		if route.undo != nil {
			if undoErr := db.InTx(ctx, func(q store.Queries) error { return route.undo(r, q, user) }); undoErr != nil {
				p.env.Logger.Error("system: stored state not restored", "user", user.Username, "error", undoErr)
			}
		}
	} else {
		v.Message = p.env.Pages.Translator(r).T("system.account_updated", user.Username)
	}
	p.audit(r, route.action, details)
}

// removeOrphan removes a managed system account without system access.
func (p *page) removeOrphan(w http.ResponseWriter, r *http.Request) {
	var v accountsView
	defer func() { p.renderAccounts(w, r, v) }()
	if err := p.env.Reauthenticate(r, r.PostFormValue("password")); err != nil {
		v.ErrorKey = webui.ReauthKey(err)
		p.audit(r, "system.account.remove", "password check failed")
		return
	}
	name := r.PostFormValue("name")
	var response gatectl.Response
	a, err := wanted(r.Context(), p.env.Store.Q(), name)
	if err == nil && a.Present {
		err = errors.New("account has system access")
	}
	if err == nil {
		response, err = p.client.Call(r.Context(), gatectl.Request{Op: gatectl.OpAccount, Actor: webui.CurrentUser(r).Username,
			Account: &gatectl.Account{Name: name}})
	}
	details := accountDetails(name, response.Message.String())
	if err != nil {
		v.Error, details = gatectl.Localize(err, p.env.Pages.Translator(r).Language), name+" · "+err.Error()
	}
	p.audit(r, "system.account.remove", details)
}

func (p *page) audit(r *http.Request, action, details string) {
	if err := p.env.Audit(r, action, details); err != nil {
		p.env.Logger.Error("system: audit entry failed", "error", err)
	}
}

func (p *page) renderAccounts(w http.ResponseWriter, r *http.Request, v accountsView) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	present, err := p.managedAccounts(ctx, webui.CurrentUser(r).Username)
	if err != nil && v.Error == "" && v.ErrorKey == "" {
		v.ErrorKey = "system.unavailable"
		p.env.Logger.Error("system: reading the system accounts failed", "error", err)
	}
	exists := map[string]bool{}
	systemKeys := map[string][]string{}
	for _, a := range present {
		exists[a.Name] = true
		systemKeys[a.Name] = a.Keys
	}
	users, dbErr := p.env.Store.Q().ListUsers(ctx)
	for _, u := range users {
		row, err := p.accountRow(ctx, u, exists[u.Username], systemKeys[u.Username])
		if err != nil {
			dbErr = err
			break
		}
		if row.Access && u.MayHaveSystemAccount() {
			delete(exists, u.Username)
		}
		v.Rows = append(v.Rows, row)
	}
	if dbErr != nil && v.Error == "" && v.ErrorKey == "" {
		v.ErrorKey = "system.unavailable"
		p.env.Logger.Error("system: reading the web users failed", "error", dbErr)
	}
	admins := map[string]bool{}
	for _, u := range users {
		if u.MayHaveSystemAccount() {
			admins[u.Username] = true
		}
	}
	for name := range exists {
		if admins[name] {
			v.Unlinked = append(v.Unlinked, name)
			for i := range v.Rows {
				if v.Rows[i].User.Username == name {
					v.Rows[i].Existing = true
				}
			}
			continue
		}
		v.Orphans = append(v.Orphans, name)
	}
	sort.Strings(v.Unlinked)
	sort.Strings(v.Orphans)
	p.env.Pages.RenderPage(w, r, "system.accounts", accountsTmpl, v)
}

// accountRow compares a web user with the account on the system: present
// tells whether it exists, system holds its keys.
func (p *page) accountRow(ctx context.Context, user store.User, present bool, system []string) (accountRow, error) {
	q := p.env.Store.Q()
	row := accountRow{User: user, Present: present}
	var err error
	if row.Access, err = q.SystemAccess(ctx, user.ID); err != nil {
		return row, err
	}
	keys, err := q.SSHKeys(ctx, user.ID)
	if err != nil {
		return row, err
	}
	stored := map[string]bool{}
	for _, k := range keys {
		stored[k.PublicKey] = true
		row.Keys = append(row.Keys, keyRow{SSHKey: k, OnSystem: slices.Contains(system, k.PublicKey)})
	}
	for _, k := range system {
		if !stored[k] {
			row.SystemKeys = append(row.SystemKeys, k)
		}
	}
	return row, nil
}
