package webui

import (
	"context"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/activate"
	"github.com/fromix-de/libgate/backup"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/settings/settingstest"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui/webuitest"
)

const testPassword = "correct horse battery"

// testEnv is the web interface of a minimal product: the page /hello and
// the settings tab "extra".
type testEnv struct {
	server  *Server
	handler http.Handler
	status  activate.Status
	// saved is the form value stored by the tab "extra"; saveErr makes
	// saving fail.
	saved   string
	saveErr error
	// browsers holds the sessions of the users.
	browsers *webuitest.Browsers
}

func newTestEnv(t *testing.T) *testEnv { return testEnvWithModules(t, nil) }

func testEnvWithModules(t *testing.T, enabled map[string]config.ModuleConfig) *testEnv {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "test.db"), time.Second, store.Schema{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	cfg := settingstest.Defaults()
	cfg.UI.DefaultLanguage, cfg.UI.Timezone = "en", "UTC"
	cfg.Auth.FailureDelay, cfg.Auth.BcryptCost = 0, 10
	cfg.Path, cfg.SettingsFile = filepath.Join(dir, "config.yaml"), filepath.Join(dir, "settings.yaml")
	for _, file := range []string{cfg.Path, cfg.SettingsFile} {
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	live, _, err := settingstest.Format.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// One user for each role, named after it.
	for _, role := range store.AllRoles {
		hash, err := HashPassword(testPassword, 10)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Q().CreateUser(ctx, string(role), hash, store.RolesOf(role), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	description := Product{
		Info:     product.Info{Name: "testGate", Service: "testgate"},
		Branding: Branding{Logo: "logo.svg", Width: 200, Height: 40, Favicon: "favicon.svg", FaviconType: "image/svg+xml", ThemeCookie: "test_theme"},
		Files: fstest.MapFS{
			"templates/page_hello.html": {Data: []byte(`{{define "content"}}<p>{{greeting}} {{template "name" .}}</p>{{end}}`)},
			"templates/shared.html": {Data: []byte(`{{define "name"}}{{.User.Username}}{{end}}` +
				`{{define "producttab"}}<p>extra={{.Data.Extra}}</p>{{end}}` +
				`{{define "setupstep"}}<p>step={{.Step.ID}} {{.Page.Data.Extra}}</p>{{end}}`)},
			"static/theme.css": {Data: []byte(":root{}")},
			"static/logo.svg":  {Data: []byte("<svg/>")},
			"static/app.css":   {Data: []byte("product")},
		},
		Funcs: map[string]any{"greeting": func() string { return "Hello" }},
		Navigation: []NavSection{{Items: []NavItem{{Path: "/hello", LabelKey: "nav.hello", Except: []string{"/hello/sub"}},
			{Path: "/users", LabelKey: "nav.users", Right: store.RightSettings}}}},
		SettingsTabs: []string{TabApprovals, TabDisplay, TabWeb, "extra", TabNotifications, TabBackup, TabRetention, TabDirectory, TabFile},
		TabPlaces:    map[string]SettingsPlace{"extra": {Group: SettingsGroupNetwork, Rank: 10}},
		Indicators:   []string{"spike"},
		NotifyEvents: settingstest.Events,
		ErrorKeys:    []ErrorKey{{Err: errTest, Key: "bad_password"}},
	}
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	auth, err := NewAuthenticator(db, live, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	env := &testEnv{}
	renderer, err := NewRenderer(RendererSettings{Product: description, Settings: live, Status: func() activate.Status { return env.status }}, catalog, logger)
	if err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load(enabled, module.Env{Logger: logger, Pages: renderer})
	if err != nil {
		t.Fatal(err)
	}
	env.server = NewServer(Deps{Product: description, Config: cfg.Base, Settings: live, Store: db, Catalog: catalog, Modules: modules,
		Backups:  &backup.Service{Info: description.Info, Store: db, Settings: live, Dir: dir, Logger: logger, Now: time.Now},
		Renderer: renderer, Auth: auth, Logger: logger})
	env.handler, err = env.server.Handler(Extension{
		Routes: func(mux *http.ServeMux) {
			mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
				renderer.Render(w, r, http.StatusOK, "hello", "nav.hello", nil)
			})
			mux.Handle("POST /hello", Require(store.RightRules, func(w http.ResponseWriter, r *http.Request) {
				env.server.Fail(w, r, "/hello", errTest)
			}))
		},
		Tabs: map[string]SettingsTab{"extra": {
			Load: func(*http.Request) (any, error) { return "stored", nil },
			Save: func(r *http.Request) (any, error) {
				if !Checking(r) {
					env.saved = r.PostFormValue("value")
				}
				return r.PostFormValue("value"), env.saveErr
			},
		}},
		SystemValues: func() []SystemValue { return []SystemValue{{"extra.path", "/var/extra"}} },
	})
	if err != nil {
		t.Fatal(err)
	}
	env.browsers = &webuitest.Browsers{Handler: env.handler, Password: testPassword}
	return env
}

func (e *testEnv) do(t *testing.T, method, target, user string, form url.Values, cookies ...string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if user != "" {
		e.browsers.Authorize(request, user)
	}
	for _, cookie := range cookies {
		request.Header.Add("Cookie", cookie)
	}
	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, request)
	return recorder
}

// post sends form as admin with a valid token.
func (e *testEnv) post(t *testing.T, target string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	form.Set(CSRFField, e.browsers.Token("admin"))
	confirmed(form)
	return e.do(t, http.MethodPost, target, "admin", form)
}

// confirmed adds the own password that changes of users ask for.
func confirmed(form url.Values) {
	if !form.Has("current_password") {
		form.Set("current_password", testPassword)
	}
}

// testPage is a module with a page in the settings menu.
type testPage struct{ pages module.PageRenderer }

func init() { module.Register("testpage", func() module.Module { return &testPage{} }) }

func (*testPage) Name() string { return "testpage" }

func (p *testPage) Init(env module.Env) error {
	p.pages = env.Pages
	return nil
}

func (p *testPage) Routes() []module.Route {
	content := template.Must(template.New("test").Parse("content of the module"))
	return []module.Route{{Method: http.MethodGet, Right: store.RightSettings, NavLabelKey: "testpage.title", SettingsGroup: SettingsGroupSecurity, SettingsRank: 25,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.pages.RenderPage(w, r, "testpage.title", content, nil) })}}
}

func TestModulePageAccess(t *testing.T) {
	const path = "/modules/testpage/"
	off := newTestEnv(t)
	if r := off.do(t, "GET", path, "admin", nil); r.Code != 404 {
		t.Fatalf("disabled: %d", r.Code)
	}
	env := testEnvWithModules(t, map[string]config.ModuleConfig{"testpage": {Enabled: true}})
	for user, want := range map[string]int{"": 401, "viewer": 403, "admin": 200} {
		r := env.do(t, "GET", path, user, nil)
		if r.Code != want {
			t.Errorf("%q status %d", user, r.Code)
		}
		if user == "admin" && !strings.Contains(r.Body.String(), "content of the module") {
			t.Error("content of the module missing")
		}
		// The page is an entry of the settings menu, not of the main
		// navigation; the search of the interface finds it for admins.
		if user != "" {
			body := env.do(t, "GET", "/hello", user, nil).Body.String()
			nav := body[strings.Index(body, "<nav "):strings.Index(body, "</nav>")]
			if strings.Contains(nav, path) {
				t.Errorf("main navigation for %s", user)
			}
			if found := strings.Contains(body, `<a href="`+path+`" data-search=`); found != (user == "admin") {
				t.Errorf("search of the interface for %s: %v", user, found)
			}
		}
		if user == "admin" && !strings.Contains(env.do(t, "GET", "/settings", user, nil).Body.String(), path) {
			t.Error("settings menu for admin")
		}
	}
	if r := env.do(t, "POST", path, "admin", nil); r.Code < 400 {
		t.Error("unexpected write route")
	}
}
