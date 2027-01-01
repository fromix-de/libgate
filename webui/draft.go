package webui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

// Settings are changed through a shared draft. A POST to a draftable route
// is not carried out but stored as a draft entry: the path, the submitted
// form and a summary of the changed fields for display. Activation replays
// the entries in order through the same handlers, so each change is
// validated and carried out by the code that handles it directly; nothing
// is implemented twice. When an entry needs the password (system settings)
// the activation asks for it once and the handlers accept the replay as
// authenticated.

// Form fields of a draftable form that are not replayed.
const (
	draftField        = "_draft"   // marks a form of the web interface that is saved in the draft
	draftKeyField     = "_key"     // distinguishes several forms posted to one path
	draftTitleField   = "_title"   // heading of the entry
	draftChangesField = "_changes" // JSON list of changed fields, written by app.js
	draftBackField    = "_back"    // page to return to
)

// secretField reports whether a form field holds a secret, such as the
// password of a parent proxy: its name ends in "_password". The draft keeps
// such a field for the activation but never shows it on a page. The field
// "password", the administrator's own password, is never stored at all.
func secretField(name string) bool { return strings.HasSuffix(name, "_password") }

// DraftChange is one changed field of a draft entry, for display.
type DraftChange struct {
	Label string `json:"l"`
	Old   string `json:"o"`
	New   string `json:"n"`
}

// draftView is a draft entry prepared for the templates.
type draftView struct {
	store.DraftEntry
	Changes []DraftChange
	Values  url.Values
	Secrets []string // names of the secret fields with a value
	Own     bool     // the user may change and activate the entry
}

// replayKey marks a request replayed by the activation.
type replayKey struct{}

// replay is the state of one activation, shared by its replayed requests.
type replay struct {
	reauthenticated bool
	err             string
	pending         bool
	notices         []string
	forms           []url.Values // of the running request, see ReplayForms
}

func contextWithReplay(ctx context.Context, state *replay) context.Context {
	return context.WithValue(ctx, replayKey{}, state)
}

func replayOf(r *http.Request) *replay {
	state, _ := r.Context().Value(replayKey{}).(*replay)
	return state
}

// Replaying reports whether r is replayed by the activation of the draft.
func Replaying(r *http.Request) bool { return replayOf(r) != nil }

// ReplayForms returns the drafted forms a request carries out: all of them
// for a path whose forms belong together, otherwise the form of the request.
func ReplayForms(r *http.Request) []url.Values {
	if state := replayOf(r); state != nil && len(state.forms) > 0 {
		return state.forms
	}
	return []url.Values{r.PostForm}
}

// ReplayError reports the error of a replayed request in words; handlers
// call it where they show an error on the page instead of failing.
func ReplayError(r *http.Request, text string) {
	if state := replayOf(r); state != nil && state.err == "" {
		state.err = text
	}
}

// ReplayPending reports that a replayed change waits for a confirmation;
// the activation stops after it.
func ReplayPending(r *http.Request) {
	if state := replayOf(r); state != nil {
		state.pending = true
	}
}

// ReplayNotice adds a message for the result of the activation, for
// example the new address of the web interface.
func ReplayNotice(r *http.Request, text string) {
	if state := replayOf(r); state != nil {
		state.notices = append(state.notices, text)
	}
}

// Reauthenticate checks the password of the signed-in user again, see
// Authenticator.Reauthenticate.
func (s *Server) Reauthenticate(r *http.Request, password string) error {
	return s.Auth.Reauthenticate(r, password)
}

// draftCheck marks a request whose form is only checked before it is saved
// in the draft; valid is set by the handler once the form is in order.
type draftCheck struct{ valid bool }

type draftCheckKey struct{}

// Checking reports whether the form of r is only checked before it is saved
// in the draft. The handler then reads and validates the form as always,
// reports the outcome to Checked and changes nothing.
func Checking(r *http.Request) bool {
	_, ok := r.Context().Value(draftCheckKey{}).(*draftCheck)
	return ok
}

// Checked records the outcome of a check. A handler shows err like when it
// saves; without an error it just returns, and the form gets into the draft.
func Checked(r *http.Request, err error) error {
	if c, ok := r.Context().Value(draftCheckKey{}).(*draftCheck); ok {
		c.valid = err == nil
	}
	return err
}

// SaveSettings saves the settings of a product, or only validates them while
// the form is checked for the draft. It returns the values to show: the
// submitted ones or, when others were saved meanwhile, those.
func SaveSettings[V settings.ProductSettings[V, C], C settings.ProductConfig](s *Server, r *http.Request, live *settings.Live[V, C], values V) (V, error) {
	languages := s.Catalog.Languages()
	if Checking(r) {
		return values, Checked(r, live.Check(values, languages))
	}
	err := live.Save(values, languages)
	if settings.Outdated(err) {
		values = live.Values()
	}
	return values, err
}

// checkForm lets the handler check a form. For a refused one it sends the
// answer of the handler, which names the reason, and reports false.
func checkForm(w http.ResponseWriter, r *http.Request, form url.Values, next http.HandlerFunc) bool {
	c := &draftCheck{}
	checked := r.Clone(context.WithValue(r.Context(), draftCheckKey{}, c))
	checked.PostForm, checked.Form = form, form
	answer := httptest.NewRecorder()
	next(answer, checked)
	if c.valid {
		return true
	}
	maps.Copy(w.Header(), answer.Header())
	w.WriteHeader(answer.Code)
	_, _ = w.Write(answer.Body.Bytes()) // the browser may be gone
	return false
}

// draftable wraps the handler of a settings form: a POST of a form marked
// with _draft stores the form in the draft, a replayed one is carried out.
// A request without the mark, for example of a script, is carried out at
// once as before; system changes then need the password field. base, if not nil,
// returns the state the form is made from; the activation refuses the
// entry when it has changed meanwhile. Handlers without base check the
// state themselves, for example by a revision field of the form. Before a form
// is saved it is checked: by check (module.Route.Check), or with nil by the
// handler itself, see Checking.
func (s *Server) draftable(reauth bool, base func() string, check func(url.Values) error, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if Replaying(r) || r.PostFormValue(draftField) == "" {
			next(w, r)
			return
		}
		form := url.Values{}
		for name, values := range r.PostForm {
			if name == CSRFField || name == "password" || strings.HasPrefix(name, "_") {
				continue
			}
			form[name] = values
		}
		back := localPath(r.PostFormValue(draftBackField), r.Referer())
		entry := store.DraftEntry{Path: r.URL.Path, Key: limit(r.PostFormValue(draftKeyField), 200), Page: back,
			Title: limit(r.PostFormValue(draftTitleField), 120), Form: form.Encode(), Reauth: reauth,
			Author: CurrentUser(r).Username, CreatedAt: s.Now()}
		if entry.Title == "" {
			entry.Title = entry.Path
		}
		entry.Summary = cleanChanges(r.PostFormValue(draftChangesField))
		if err := s.keepSecrets(r.Context(), &entry, form); err != nil {
			s.Fail(w, r, back, err)
			return
		}
		if _, scripted := r.PostForm[draftChangesField]; scripted && entry.Summary == "null" {
			// Every field is back at its current value: nothing to activate.
			if err := s.Store.Q().DeleteDraftKey(r.Context(), entry.Path, entry.Key); err != nil {
				s.Fail(w, r, back, err)
				return
			}
			Redirect(w, r, back, "draft_unchanged")
			return
		}
		if check != nil {
			if err := check(form); err != nil {
				s.Fail(w, r, back, err)
				return
			}
		} else if !checkForm(w, r, form, next) {
			return
		}
		if base != nil {
			entry.Base = base()
		}
		if err := s.Store.Q().PutDraft(r.Context(), entry); err != nil {
			s.Fail(w, r, back, err)
			return
		}
		Redirect(w, r, back, "drafted")
	}
}

// secretChange stands for the value of a changed secret field in the list of
// changes; app.js writes the same.
const secretChange = "••••••"

// keepSecrets keeps the secrets of an earlier draft of the same form: the
// page never shows them, so that the form sends their fields empty. A secret
// is dropped when the host or user it belongs to has changed.
func (s *Server) keepSecrets(ctx context.Context, entry *store.DraftEntry, form url.Values) error {
	entries, err := s.Store.Q().Draft(ctx)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(entries, func(e store.DraftEntry) bool { return e.Path == entry.Path && e.Key == entry.Key })
	if at < 0 {
		return nil
	}
	old, err := url.ParseQuery(entries[at].Form)
	if err != nil {
		return err
	}
	kept := false
	for name := range old {
		if _, sent := form[name]; secretField(name) && sent && form.Get(name) == "" && old.Get(name) != "" && sameLogin(name, old, form) {
			form.Set(name, old.Get(name))
			kept = true
		}
	}
	if !kept {
		return nil
	}
	entry.Form = form.Encode()
	var changes, before []DraftChange
	_ = json.Unmarshal([]byte(entry.Summary), &changes)
	_ = json.Unmarshal([]byte(entries[at].Summary), &before)
	for _, c := range before {
		if c.New == secretChange && !slices.Contains(changes, c) {
			changes = append(changes, c)
		}
	}
	data, err := json.Marshal(changes)
	entry.Summary = string(data)
	return err
}

// sameLogin reports whether the fields beside a secret that say whose it is
// are unchanged: PREFIX_host, _address, _user and _username of
// PREFIX_password and, for one of several secrets of a login, of
// PREFIX_NAME_password.
func sameLogin(secret string, old, form url.Values) bool {
	prefix := strings.TrimSuffix(secret, "password")
	for prefix != "" {
		for _, name := range []string{"host", "address", "user", "username"} {
			if !strings.EqualFold(strings.TrimSpace(old.Get(prefix+name)), strings.TrimSpace(form.Get(prefix+name))) {
				return false
			}
		}
		prefix = prefix[:strings.LastIndex(strings.TrimSuffix(prefix, "_"), "_")+1]
	}
	return true
}

// Draftable wraps the handler of a product settings form posted to a path
// of its own: the form is saved in the draft and carried out on activation.
func (s *Server) Draftable(next http.HandlerFunc) http.HandlerFunc {
	return s.draftable(false, s.settingsBase, nil, next)
}

// cleanChanges keeps a bounded, well-formed list of changed fields.
func cleanChanges(text string) string {
	var changes []DraftChange
	if json.Unmarshal([]byte(text), &changes) != nil {
		changes = nil
	}
	if len(changes) > 50 {
		changes = changes[:50]
	}
	for i := range changes {
		changes[i] = DraftChange{limit(changes[i].Label, 120), limit(changes[i].Old, 300), limit(changes[i].New, 300)}
	}
	data, _ := json.Marshal(changes)
	return string(data)
}

func limit(s string, n int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// localPath returns a path of this server: the first candidate that is a
// local absolute path, else /settings.
func localPath(candidates ...string) string {
	for _, c := range candidates {
		u, err := url.Parse(c)
		if err != nil || c == "" {
			continue
		}
		if u.Host != "" || u.Scheme != "" {
			// A referer is absolute; keep only its path and query.
			u = &url.URL{Path: u.Path, RawQuery: u.RawQuery}
		}
		if strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") {
			q := u.Query()
			q.Del("ok")
			q.Del("err")
			u.RawQuery = q.Encode()
			return u.String()
		}
	}
	return "/settings"
}

// ownDraft returns the entries the user of r may change and activate: each
// needs the right of its form. The others stay for a user who has it.
func (s *Server) ownDraft(r *http.Request) ([]store.DraftEntry, error) {
	entries, err := s.Store.Q().Draft(r.Context())
	user := CurrentUser(r)
	return slices.DeleteFunc(entries, func(e store.DraftEntry) bool { return !user.May(s.formRight(e.Path)) }), err
}

// draftViews loads the draft for display.
func (s *Server) draftViews(r *http.Request) ([]draftView, error) {
	entries, err := s.Store.Q().Draft(r.Context())
	if err != nil {
		return nil, err
	}
	views := make([]draftView, 0, len(entries))
	for _, e := range entries {
		v := draftView{DraftEntry: e, Own: CurrentUser(r).May(s.formRight(e.Path))}
		_ = json.Unmarshal([]byte(e.Summary), &v.Changes)
		v.Values, _ = url.ParseQuery(e.Form)
		for name := range v.Values {
			if secretField(name) {
				if v.Values.Get(name) != "" {
					v.Secrets = append(v.Secrets, name)
				}
				delete(v.Values, name)
			}
		}
		if len(v.Changes) == 0 {
			v.Changes = formValues(v.Values)
		}
		views = append(views, v)
	}
	return views, nil
}

// formValues lists the values of an entry saved without a list of changes,
// e.g. by a browser without script: the review never hides what it activates.
func formValues(values url.Values) []DraftChange {
	var changes []DraftChange
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if name != "kind" && name != "revision" && name != "old" && !strings.HasPrefix(name, "old_") {
			changes = append(changes, DraftChange{Label: name, New: strings.Join(values[name], ", ")})
		}
	}
	return changes
}

// draftOrder puts product settings first and what may wait for a
// confirmation from a new connection last: the forms carried out together
// and the changes of the management access. It returns the entries of each
// request.
func draftOrder(entries []store.DraftEntry, together map[string]bool) [][]store.DraftEntry {
	ordered := slices.Clone(entries)
	rank := func(e store.DraftEntry) int {
		switch {
		case !e.Reauth:
			return 0
		case strings.HasSuffix(e.Path, "/modules/system/source"):
			return 3
		case together[e.Path]:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(ordered, func(a, b store.DraftEntry) int { return rank(a) - rank(b) })
	var groups [][]store.DraftEntry
	for _, e := range ordered {
		at := slices.IndexFunc(groups, func(g []store.DraftEntry) bool { return together[e.Path] && g[0].Path == e.Path })
		if at < 0 {
			groups = append(groups, []store.DraftEntry{e})
		} else {
			groups[at] = append(groups[at], e)
		}
	}
	return groups
}

// settingsBase identifies the state of the settings file.
func (s *Server) settingsBase() string {
	content, err := s.Settings.Content()
	if err != nil {
		return "unreadable"
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// activationResult is shown after an activation.
type activationResult struct {
	Applied   []string
	Failed    string
	Error     string
	Pending   bool
	Remaining int
	Notices   []string
}

func (s *Server) handleActivate(w http.ResponseWriter, r *http.Request) {
	// A closed browser must not interrupt the activation: what is active
	// leaves the draft and stands in the audit log.
	r = r.WithContext(context.WithoutCancel(r.Context()))
	ctx := r.Context()
	entries, err := s.ownDraft(r)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	if len(entries) == 0 {
		Redirect(w, r, "/settings", "")
		return
	}
	state := &replay{}
	if slices.ContainsFunc(entries, func(e store.DraftEntry) bool { return e.Reauth }) {
		if err := s.Reauthenticate(r, r.PostFormValue("password")); err != nil {
			s.auditDraft(r, actionActivate, auditBadPassword)
			s.Fail(w, r, changesPath, err)
			return
		}
		state.reauthenticated = true
	}
	var result activationResult
	// The settings file is checked once before anything is carried out:
	// the entries change it in turn.
	start := s.settingsBase()
	if slices.ContainsFunc(entries, func(e store.DraftEntry) bool { return e.Base != "" && e.Base != start }) {
		result.Failed = s.Renderer.Translator(r).T("settings.draft_stale")
		result.Error = s.Renderer.Translator(r).T("settings.draft_stale_hint")
		result.Remaining = len(entries)
		s.auditDraft(r, actionActivate, "refused: settings file changed since the draft was saved")
		s.showChanges(w, r, http.StatusConflict, changesPage{Result: &result})
		return
	}
	result.Remaining = len(entries)
	for _, group := range draftOrder(entries, s.together) {
		ok, message := s.replayEntries(r, state, group)
		if !ok {
			result.Failed, result.Error = titles(group), message
			break
		}
		for _, e := range group {
			if err := s.Store.Q().DeleteDraft(ctx, e.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				s.Logger.Error("removing an activated draft entry failed", "error", err)
			}
			result.Applied = append(result.Applied, e.Title)
		}
		result.Remaining -= len(group)
		if state.pending {
			result.Pending = true
			break
		}
	}
	// What is left, also of users with other rights, was saved on the state
	// this activation started from.
	if err := s.Store.Q().RebaseDraft(ctx, start, s.settingsBase()); err != nil {
		s.Logger.Error("moving the draft to the new settings failed", "error", err)
	}
	result.Notices = state.notices
	s.auditDraft(r, actionActivate, activationDetails(result))
	s.showChanges(w, r, http.StatusOK, changesPage{Result: &result})
}

// titles names the entries of one request.
func titles(group []store.DraftEntry) string {
	var list []string
	for _, e := range group {
		list = append(list, e.Title)
	}
	return strings.Join(list, ", ")
}

// replayEntries carries out the entries of one request through the handler
// of their path. The handler of forms that belong together reads all of them
// with ReplayForms.
func (s *Server) replayEntries(parent *http.Request, state *replay, group []store.DraftEntry) (bool, string) {
	state.err, state.pending, state.forms = "", false, nil
	for _, e := range group {
		form, err := url.ParseQuery(e.Form)
		if err != nil {
			return false, err.Error()
		}
		state.forms = append(state.forms, form)
	}
	e := group[0]
	if s.refused(e.Path) {
		return false, s.Renderer.Translator(parent).T("pair.refused")
	}
	ctx, cancel := context.WithTimeout(contextWithReplay(parent.Context(), state), 10*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Path, strings.NewReader(e.Form))
	if err != nil {
		return false, err.Error()
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Host, request.TLS, request.RemoteAddr = parent.Host, parent.TLS, parent.RemoteAddr
	if forwarded := parent.Header.Get("X-Forwarded-For"); forwarded != "" {
		request.Header.Set("X-Forwarded-For", forwarded)
	}
	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, request)
	if state.err != "" {
		if messageKey.MatchString(state.err) {
			return false, s.Renderer.Translator(parent).T(state.err)
		}
		return false, state.err
	}
	if recorder.Code >= 400 {
		return false, fmt.Sprintf("%d %s", recorder.Code, strings.TrimSpace(firstLine(recorder.Body.String())))
	}
	if location := recorder.Header().Get("Location"); location != "" {
		if u, err := url.Parse(location); err == nil && u.Query().Get("err") != "" {
			return false, s.Renderer.Translator(parent).T("flash." + u.Query().Get("err"))
		}
	}
	return true, ""
}

// messageKey matches a translation key reported by ReplayError.
var messageKey = regexp.MustCompile(`^[a-z_]+(\.[a-z0-9_]+)+$`)

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

func (s *Server) handleDiscardDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	entries, err := s.ownDraft(r)
	if err == nil {
		err = s.Store.InTx(ctx, func(q store.Queries) error {
			for _, e := range entries {
				if err := q.DeleteDraft(ctx, e.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
			}
			return nil
		})
	}
	if err != nil {
		s.Fail(w, r, "/settings", err)
		return
	}
	if len(entries) > 0 {
		s.auditDraft(r, actionDiscard, titles(entries))
	}
	Redirect(w, r, localPath(r.PostFormValue(draftBackField), r.Referer()), "discarded")
}

func (s *Server) handleDeleteDraftEntry(w http.ResponseWriter, r *http.Request, id int64) {
	entries, err := s.ownDraft(r)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	if !slices.ContainsFunc(entries, func(e store.DraftEntry) bool { return e.ID == id }) {
		s.Fail(w, r, changesPath, store.ErrNotFound)
		return
	}
	if err := s.Store.Q().DeleteDraft(r.Context(), id); err != nil {
		s.Fail(w, r, changesPath, err)
		return
	}
	Redirect(w, r, localPath(r.PostFormValue(draftBackField), changesPath), "deleted")
}

func (s *Server) auditDraft(r *http.Request, action, details string) {
	if err := s.Audit(r.Context(), s.Store.Q(), r, action, details); err != nil {
		s.Logger.Error("audit failed", "error", err)
	}
}
