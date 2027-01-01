package system

import (
	"context"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/store"
)

// fakeSystem plays gatectl for the managed accounts: it keeps the accounts
// with their keys and refuses what gatectl refuses.
type fakeSystem struct {
	accounts map[string][]string
	fail     error // returned by the next account change
}

func (f *fakeSystem) Call(_ context.Context, r gatectl.Request) (gatectl.Response, error) {
	switch r.Op {
	case gatectl.OpState:
		var list []gatectl.Account
		for name, keys := range f.accounts {
			list = append(list, gatectl.Account{Name: name, Present: true, Keys: keys})
		}
		return gatectl.Response{State: &gatectl.State{Accounts: list}}, nil
	case gatectl.OpAccount:
		if err := f.fail; err != nil {
			f.fail = nil
			return gatectl.Response{}, err
		}
		a := r.Account
		if !a.Present {
			if _, ok := f.accounts[a.Name]; ok && len(f.accounts) <= 1 {
				return gatectl.Response{}, errors.New("letztes Administratorkonto")
			}
			delete(f.accounts, a.Name)
			return gatectl.Response{}, nil
		}
		for _, k := range a.Keys {
			if !strings.HasPrefix(k, "ssh-") {
				return gatectl.Response{}, errors.New("kein unterstützter Schlüssel")
			}
		}
		f.accounts[a.Name] = slices.Clone(a.Keys)
		return gatectl.Response{}, nil
	}
	return gatectl.Response{}, errors.New("unexpected request")
}

type capture struct {
	german
	view accountsView
}

// german answers in German, as the installed products do by default.
type german struct{}

func (german) Translator(*http.Request) i18n.Translator { return i18n.Translator{Language: "de"} }

func (c *capture) RenderPage(_ http.ResponseWriter, _ *http.Request, _ string, _ *template.Template, data any) {
	c.view, _ = data.(accountsView)
}

func (*capture) Location() *time.Location                                         { return time.UTC }
func (*capture) RenderChanges(http.ResponseWriter, *http.Request, module.Outcome) {}

type accountsEnv struct {
	t     *testing.T
	db    *store.Store
	sys   *fakeSystem
	p     *page
	pages *capture
}

func newAccountsEnv(t *testing.T) *accountsEnv {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"), time.Second, store.Schema{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &accountsEnv{t: t, db: db, sys: &fakeSystem{accounts: map[string][]string{}}, pages: &capture{}}
	e.p = &page{client: &tracker{caller: e.sys}, env: module.Env{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Store: db, Pages: e.pages,
		Reauthenticate: func(*http.Request, string) error { return nil },
		Audit:          func(*http.Request, string, string) error { return nil },
	}}
	return e
}

func (e *accountsEnv) user(name string, role store.Role, access bool) int64 {
	e.t.Helper()
	ctx := context.Background()
	id, err := e.db.Q().CreateUser(ctx, name, "$2a$10$abcdefghijklmnopqrstuv", store.RolesOf(role), time.Now())
	if err == nil && access {
		err = e.db.Q().SetSystemAccess(ctx, id, true, time.Now())
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

// post sends a form to an account route and returns the rendered view.
func (e *accountsEnv) post(path string, form url.Values) accountsView {
	e.t.Helper()
	r := httptest.NewRequest("POST", "/modules/system/"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.pages.view = accountsView{}
	for _, route := range e.p.accountRoutes() {
		if route.path == path {
			e.p.accountChange(httptest.NewRecorder(), r, route)
			return e.pages.view
		}
	}
	e.t.Fatalf("no route %s", path)
	return accountsView{}
}

func (e *accountsEnv) changed(name string) error {
	return e.p.UserChanged(httptest.NewRequest("POST", "/users", nil), name)
}

func (e *accountsEnv) view() accountsView {
	e.pages.view = accountsView{}
	e.p.renderAccounts(httptest.NewRecorder(), httptest.NewRequest("GET", "/modules/system/accounts", nil), accountsView{})
	return e.pages.view
}

func row(v accountsView, name string) accountRow {
	for _, r := range v.Rows {
		if r.User.Username == name {
			return r
		}
	}
	return accountRow{}
}

func form(id int64, pairs ...string) url.Values {
	v := url.Values{"user_id": {strconv.FormatInt(id, 10)}}
	for i := 0; i+1 < len(pairs); i += 2 {
		v.Add(pairs[i], pairs[i+1])
	}
	return v
}

const keyA, keyB = "ssh-ed25519 AAAAkeyA a@host", "ssh-ed25519 AAAAkeyB b@host"

// TestAccountLifecycle walks through creating, keying, revoking, granting,
// demoting and deleting, and checks after every step that the page shows
// what the system holds.
func TestAccountLifecycle(t *testing.T) {
	e := newAccountsEnv(t)
	// The installer created admin with a key; bootstrap adopts both.
	e.sys.accounts["admin"] = []string{keyA}
	admin := e.user("admin", store.RoleAdmin, false)
	e.p.bootstrap(context.Background())
	if r := row(e.view(), "admin"); !r.Access || !r.Present || len(r.Keys) != 1 || !r.Keys[0].OnSystem || len(r.SystemKeys) != 0 {
		t.Fatalf("bootstrap: %+v", r)
	}

	// Created with system account on the users page.
	bob := e.user("bob", store.RoleAdmin, true)
	if err := e.changed("bob"); err != nil || e.sys.accounts["bob"] == nil && len(e.sys.accounts) != 2 {
		t.Fatal("create", err, e.sys.accounts)
	}
	if _, ok := e.sys.accounts["bob"]; !ok {
		t.Fatal("account bob missing")
	}

	// Add, delete and add again a key: the reported case.
	if v := e.post("accounts/key-add", form(bob, "key", keyB)); v.Error != "" || v.ErrorKey != "" {
		t.Fatal("key-add", v.Error, v.ErrorKey)
	}
	r := row(e.view(), "bob")
	if !slices.Equal(e.sys.accounts["bob"], []string{keyB}) || len(r.Keys) != 1 || !r.Keys[0].OnSystem {
		t.Fatalf("after key-add: %v %+v", e.sys.accounts["bob"], r)
	}
	e.post("accounts/key-delete", form(bob, "key_id", strconv.FormatInt(r.Keys[0].ID, 10)))
	if r := row(e.view(), "bob"); len(e.sys.accounts["bob"]) != 0 || len(r.Keys) != 0 || !r.Access || !r.Present {
		t.Fatalf("after key-delete: %v %+v", e.sys.accounts["bob"], r)
	}
	e.post("accounts/key-add", form(bob, "key", keyB))
	if r := row(e.view(), "bob"); !slices.Equal(e.sys.accounts["bob"], []string{keyB}) || !r.Access || !r.Keys[0].OnSystem {
		t.Fatalf("after second key-add: %v %+v", e.sys.accounts["bob"], r)
	}

	// Several keys in one field, e.g. from a file, arrive together.
	e.post("accounts/key-add", form(bob, "key", "# comment\n"+keyA+"\r\n\r\n"))
	if !slices.Equal(e.sys.accounts["bob"], []string{keyB, keyA}) {
		t.Fatal("file keys", e.sys.accounts["bob"])
	}
	e.post("accounts/key-delete", form(bob, "key_id", strconv.FormatInt(row(e.view(), "bob").Keys[1].ID, 10)))

	// A key gatectl refuses is not kept.
	if v := e.post("accounts/key-add", form(bob, "key", "not-a-key")); v.Error == "" {
		t.Fatal("refused key without error")
	}
	if r := row(e.view(), "bob"); len(r.Keys) != 1 {
		t.Fatalf("refused key stored: %+v", r.Keys)
	}

	// Revoke removes the account, keys stay stored but inactive; no key
	// can be added without system account.
	e.post("accounts/revoke", form(bob))
	if r := row(e.view(), "bob"); r.Access || r.Present || len(r.Keys) != 1 {
		t.Fatalf("after revoke: %+v", r)
	}
	if _, ok := e.sys.accounts["bob"]; ok {
		t.Fatal("account bob remains")
	}
	if v := e.post("accounts/key-add", form(bob, "key", keyA)); v.ErrorKey != "system.key_needs_account" {
		t.Fatal("key without account", v.ErrorKey)
	}

	// Grant writes the account again with the stored key.
	e.post("accounts/grant", form(bob))
	if r := row(e.view(), "bob"); !r.Access || !r.Present || !slices.Equal(e.sys.accounts["bob"], []string{keyB}) {
		t.Fatalf("after grant: %v %+v", e.sys.accounts["bob"], r)
	}

	// A grant gatectl refuses is undone.
	e.post("accounts/revoke", form(bob))
	e.sys.fail = errors.New("refused")
	if v := e.post("accounts/grant", form(bob)); v.Error == "" {
		t.Fatal("refused grant without error")
	}
	if r := row(e.view(), "bob"); r.Access || r.Present {
		t.Fatalf("refused grant kept: %+v", r)
	}
	e.post("accounts/grant", form(bob))

	// An account missing on the system shows as missing with access.
	delete(e.sys.accounts, "bob")
	if r := row(e.view(), "bob"); !r.Access || r.Present {
		t.Fatalf("missing account: %+v", r)
	}
	e.post("accounts/grant", form(bob))
	if _, ok := e.sys.accounts["bob"]; !ok {
		t.Fatal("rewrite failed")
	}

	// Demoted on the users page: access and account go.
	ctx := context.Background()
	if err := e.db.Q().SetUserRoles(ctx, bob, store.RolesOf(store.RoleViewer)); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Q().SetSystemAccess(ctx, bob, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.changed("bob"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.sys.accounts["bob"]; ok {
		t.Fatal("demoted user keeps the account")
	}

	// Deleted on the users page: nothing left, no error.
	if err := e.db.Q().DeleteUser(ctx, bob); err != nil {
		t.Fatal(err)
	}
	if err := e.changed("bob"); err != nil {
		t.Fatal(err)
	}

	// The last administrator account stays; the revoke is undone.
	if v := e.post("accounts/revoke", form(admin)); v.Error == "" {
		t.Fatal("last account revoked without error")
	}
	if r := row(e.view(), "admin"); !r.Access || !r.Present {
		t.Fatalf("last account: %+v", r)
	}

	// A sync error reaches the users page.
	e.sys.fail = errors.New("refused")
	if err := e.changed("admin"); err == nil {
		t.Fatal("sync error swallowed")
	}

	// A system key that is not stored is shown for adoption.
	e.sys.accounts["admin"] = append(e.sys.accounts["admin"], keyB)
	if r := row(e.view(), "admin"); !slices.Equal(r.SystemKeys, []string{keyB}) {
		t.Fatalf("system keys: %+v", r.SystemKeys)
	}
	e.post("accounts/key-add", form(admin, "key", keyB))
	if r := row(e.view(), "admin"); len(r.SystemKeys) != 0 || len(r.Keys) != 2 {
		t.Fatalf("adopted: %+v", r)
	}
}
