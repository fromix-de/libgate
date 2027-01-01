package webui

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui/webuitest"
)

// as sends a form of user with a valid token.
func (e *testEnv) as(t *testing.T, user, target string, form url.Values) (code int, location, body string) {
	t.Helper()
	if form == nil {
		form = url.Values{}
	}
	form.Set(CSRFField, e.browsers.Token(user))
	confirmed(form)
	r := e.do(t, http.MethodPost, target, user, form)
	return r.Code, r.Header().Get("Location"), r.Body.String()
}

// TestRolesReachTheirPages compares every role with the pages and forms it is
// meant for; everybody else is refused.
func TestRolesReachTheirPages(t *testing.T) {
	env := newTestEnv(t)
	var users []string
	for _, role := range store.AllRoles {
		users = append(users, string(role))
	}
	env.browsers.CheckAccess(t, users, map[string]string{
		"GET /hello":                     "admin system rules approval audit viewer",
		"GET /settings?tab=display":      "admin system rules audit",
		"GET /settings/review":           "admin system rules audit",
		"GET /users":                     "admin system rules audit",
		"GET /audit":                     "admin system rules audit",
		"GET /documentation":             "admin system rules audit",
		"POST /users":                    "admin system",
		"POST /users/99":                 "admin system",
		"POST /users/99/delete":          "admin system",
		"POST /settings/display":         "admin system",
		"POST /settings/web":             "admin system",
		"POST /settings/backup":          "admin",
		"POST /settings/backup/schedule": "admin system",
		"GET /settings/backup/files/x":   "admin",
		"POST /settings/directory":       "admin",
		"POST /settings/extra":           "admin rules",
		"POST /settings/approvals":       "admin rules",
		"POST /settings/unknown":         "admin system",
		"POST /hello":                    "admin rules",
		"POST /anomalies/reactions":      "admin rules approval",
	})
	webuitest.OnlyOpenForms(t, "server.go", "/account", "/account/second-factor/{action}")
}

// TestNobodyGivesOutMoreRights: managing users does not lead to the rights of
// an administrator, neither with a role nor with the password of one.
func TestNobodyGivesOutMoreRights(t *testing.T) {
	env := newTestEnv(t)
	path := func(name string) string { return "/users/" + strconv.FormatInt(env.user(t, name).ID, 10) }
	const password = "another long password"
	for _, c := range []struct {
		name, target string
		form         url.Values
	}{
		{"new administrator", "/users", url.Values{"username": {"eve"}, "password": {password}, "role": {"admin"}}},
		{"new rule management", "/users", url.Values{"username": {"eve"}, "password": {password}, "role": {"audit", "rules"}}},
		{"own role", path("system"), url.Values{"role": {"system", "rules"}}},
		{"other user to administrator", path("viewer"), url.Values{"role": {"admin"}}},
		{"password of an administrator", path("admin"), url.Values{"role": {"system"}, "password": {password}}},
		{"password of the rule management", path("rules"), url.Values{"role": {"audit"}, "password": {password}}},
		{"delete an administrator", path("admin") + "/delete", nil},
		{"second factor of an administrator", path("admin") + "/second-factor/reset", url.Values{"password": {testPassword}}},
	} {
		if code, location, _ := env.as(t, "system", c.target, c.form); code != http.StatusSeeOther || !strings.Contains(location, "err=role_beyond") {
			t.Errorf("%s: %d %q", c.name, code, location)
		}
	}
	if _, err := env.server.Store.Q().UserByName(context.Background(), "eve"); err == nil {
		t.Error("user created")
	}
	if _, location, _ := env.as(t, "system", "/users", url.Values{"username": {"rev"}, "password": {password}, "role": {"audit"}}); !strings.Contains(location, "ok=") {
		t.Errorf("new user for the audit: %q", location)
	}
	if _, location, _ := env.as(t, "admin", "/users", url.Values{"username": {"none"}, "password": {password}}); !strings.Contains(location, "err=no_role") {
		t.Errorf("no role: %q", location)
	}
	if _, location, _ := env.as(t, "admin", path("rev"), url.Values{"role": {"system", "rules", "audit"}}); !strings.Contains(location, "ok=") ||
		env.user(t, "rev").Roles != "system,rules" {
		t.Errorf("several roles: %q %+v", location, env.user(t, "rev"))
	}
	page := env.do(t, http.MethodGet, "/users", "system", nil).Body.String()
	if strings.Contains(page, `value="admin"`) || strings.Contains(page, `action="`+path("admin")+`"`) || !strings.Contains(page, `action="`+path("viewer")+`"`) {
		t.Error("the page offers more than the user may do")
	}
}

// TestDraftIsActivatedByItsRole: each user activates and removes only the
// entries they could save themselves; the others stay.
func TestDraftIsActivatedByItsRole(t *testing.T) {
	env := newTestEnv(t)
	draft := func(user, path, value string) string {
		code, location, body := env.as(t, user, path, url.Values{"value": {value}, "_draft": {"1"}, "_title": {path},
			"_back": {"/settings?tab=extra"}, "_changes": {`[{"l":"Value","o":"a","n":"b"}]`}})
		if code != http.StatusSeeOther {
			t.Fatalf("draft: %d %s", code, body)
		}
		return location
	}
	draft("rules", "/settings/extra", "of the rules")
	entries := func() []store.DraftEntry {
		list, err := env.server.Store.Q().Draft(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	id := strconv.FormatInt(entries()[0].ID, 10)
	page := env.do(t, http.MethodGet, "/settings/review", "system", nil).Body.String()
	if strings.Contains(page, `/settings/draft/`+id+`/delete`) || strings.Contains(page, `action="/settings/activate"`) {
		t.Error("the page offers the entry of another role")
	}
	env.as(t, "system", "/settings/activate", nil)
	env.as(t, "system", "/settings/draft/"+id+"/delete", nil)
	env.as(t, "system", "/settings/draft/discard", nil)
	env.as(t, "audit", "/settings/activate", nil)
	if len(entries()) != 1 || env.saved != "" {
		t.Fatalf("another role changed the entry: %+v, saved %q", entries(), env.saved)
	}
	env.as(t, "rules", "/settings/activate", nil)
	if len(entries()) != 0 || env.saved != "of the rules" {
		t.Fatalf("own entry: %+v, saved %q", entries(), env.saved)
	}
}

// TestReadersCannotChangeSettings: without the right the fields of a page are
// disabled and nothing is saved.
func TestReadersCannotChangeSettings(t *testing.T) {
	env := newTestEnv(t)
	for _, tab := range []string{"display", "web", "directory", "extra"} {
		page := env.do(t, http.MethodGet, "/settings?tab="+tab, "audit", nil).Body.String()
		if !strings.Contains(page, `<fieldset class="bare read-only" disabled>`) || strings.Contains(page, `!MISSING`) {
			t.Errorf("%s is not read only", tab)
		}
		if page := env.do(t, http.MethodGet, "/settings?tab="+tab, "admin", nil).Body.String(); strings.Contains(page, "read-only") {
			t.Errorf("%s is read only for the administrator", tab)
		}
	}
}
