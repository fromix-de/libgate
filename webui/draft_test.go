package webui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/fromix-de/libgate/store"
)

func TestDraftOrderPutsAccessLast(t *testing.T) {
	entries := []store.DraftEntry{
		{ID: 1, Path: "/modules/system/source", Reauth: true},
		{ID: 2, Path: "/modules/system/net", Reauth: true},
		{ID: 3, Path: "/settings/display"},
		{ID: 4, Path: "/modules/system/time/zone", Reauth: true},
		{ID: 5, Path: "/modules/system/net", Reauth: true},
	}
	var ids [][]int64
	for _, group := range draftOrder(entries, map[string]bool{"/modules/system/net": true}) {
		var list []int64
		for _, e := range group {
			list = append(list, e.ID)
		}
		ids = append(ids, list)
	}
	if want := [][]int64{{3}, {4}, {2, 5}, {1}}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
}

func TestLocalPathKeepsOnlyLocalTargets(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"/settings?tab=web&ok=saved", "/settings?tab=web"},
		{"https://example.org/modules/system/?err=x", "/modules/system/"},
		{"//evil.example/x", "/x"},
		{"javascript:alert(1)", "/settings"},
		{"", "/settings"},
	} {
		if got := localPath(c.in); got != c.want {
			t.Errorf("localPath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCleanChangesBoundsTheSummary(t *testing.T) {
	if got := cleanChanges("not json"); got != "null" {
		t.Fatalf("invalid summary = %q", got)
	}
	if got := cleanChanges(`[{"l":"Zeitzone","o":"UTC","n":"Europe/Berlin"}]`); got != `[{"l":"Zeitzone","o":"UTC","n":"Europe/Berlin"}]` {
		t.Fatalf("summary = %q", got)
	}
}

func TestReauthenticatePassesReplayedRequests(t *testing.T) {
	r := httptest.NewRequest("POST", "/modules/system/net", nil)
	state := &replay{reauthenticated: true}
	r = r.WithContext(contextWithReplay(r.Context(), state))
	var a *Authenticator
	if err := a.Reauthenticate(r, ""); err != nil {
		t.Fatalf("replayed request: %v", err)
	}
	ReplayError(r, "first")
	ReplayError(r, "second")
	if state.err != "first" {
		t.Fatalf("error = %q", state.err)
	}
}

func TestDraftIsActivatedTogether(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	draft := func(value, changes string) *httptest.ResponseRecorder {
		return env.post(t, "/settings/extra", url.Values{"value": {value}, "_draft": {"1"}, "_title": {"Extra"},
			"_back": {"/settings?tab=extra"}, "_changes": {changes}})
	}
	if r := draft("drafted", `[{"l":"Value","o":"stored","n":"drafted"}]`); !strings.Contains(r.Header().Get("Location"), "ok=drafted") || env.saved != "" {
		t.Fatalf("draft: %d %q, saved %q", r.Code, r.Header().Get("Location"), env.saved)
	}
	if r := env.do(t, http.MethodGet, "/settings/review", "admin", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "drafted") {
		t.Fatalf("review: %d", r.Code)
	}
	if r := env.post(t, "/settings/activate", url.Values{}); r.Code != http.StatusOK || env.saved != "drafted" {
		t.Fatalf("activate: %d, saved %q", r.Code, env.saved)
	}
	if entries, _ := env.server.Store.Q().Draft(ctx); len(entries) != 0 {
		t.Fatalf("draft after activation: %+v", entries)
	}

	// A form without differences removes its entry.
	draft("again", `[{"l":"Value","o":"stored","n":"again"}]`)
	if r := draft("stored", "null"); !strings.Contains(r.Header().Get("Location"), "ok=draft_unchanged") {
		t.Fatalf("unchanged: %q", r.Header().Get("Location"))
	}
	if entries, _ := env.server.Store.Q().Draft(ctx); len(entries) != 0 {
		t.Fatalf("unchanged entry kept: %+v", entries)
	}

	// A refused change stops the activation and stays in the draft.
	draft("bad", `[{"l":"Value","o":"stored","n":"bad"}]`)
	env.saved, env.saveErr = "", errors.New("refused by the product")
	if r := env.post(t, "/settings/activate", url.Values{}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "refused by the product") {
		t.Fatalf("failed activation: %d", r.Code)
	}
	if entries, _ := env.server.Store.Q().Draft(ctx); len(entries) != 1 {
		t.Fatalf("draft after failure: %+v", entries)
	}

	// A value that is refused at once does not replace the drafted one.
	if r := draft("worse", `[{"l":"Value","o":"stored","n":"worse"}]`); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "refused by the product") {
		t.Fatalf("refused draft: %d", r.Code)
	}
	if entries, _ := env.server.Store.Q().Draft(ctx); len(entries) != 1 || !strings.Contains(entries[0].Form, "bad") {
		t.Fatalf("draft after a refused form: %+v", entries)
	}

	// Without the mark the form is carried out at once, as for scripts.
	env.saveErr = nil
	env.post(t, "/settings/extra", url.Values{"value": {"direct"}})
	if env.saved != "direct" {
		t.Fatalf("direct save: %q", env.saved)
	}
}

func TestDraftKeepsSecretsOffThePage(t *testing.T) {
	env := newTestEnv(t)
	env.post(t, "/settings/extra", url.Values{"value": {"v"}, "proxy_password": {"geheim"}, "_draft": {"1"},
		"_title": {"Extra"}, "_back": {"/settings?tab=extra"}, "_changes": {`[{"l":"Value","o":"stored","n":"v"}]`}})
	entries, err := env.server.Store.Q().Draft(context.Background())
	if err != nil || len(entries) != 1 || !strings.Contains(entries[0].Form, "proxy_password=geheim") {
		t.Fatalf("draft = %+v, %v", entries, err)
	}
	for _, target := range []string{"/settings?tab=extra", "/settings/review"} {
		if body := env.do(t, http.MethodGet, target, "admin", nil).Body.String(); strings.Contains(body, "geheim") {
			t.Fatalf("%s shows the secret", target)
		}
	}
}

// The page never shows a drafted secret, so that saving the form again sends
// its field empty.
func TestDraftKeepsItsSecret(t *testing.T) {
	env := newTestEnv(t)
	save := func(changes string, fields ...string) string {
		form := url.Values{"_draft": {"1"}, "_title": {"Extra"}, "_back": {"/settings?tab=extra"}, "_changes": {changes}}
		for i := 0; i < len(fields); i += 2 {
			form.Set(fields[i], fields[i+1])
		}
		env.post(t, "/settings/extra", form)
		entries, err := env.server.Store.Q().Draft(context.Background())
		if err != nil || len(entries) > 1 {
			t.Fatalf("draft = %+v, %v", entries, err)
		}
		if len(entries) == 0 {
			return "none"
		}
		values, _ := url.ParseQuery(entries[0].Form)
		return values.Get("proxy_password") + strings.Repeat("*", strings.Count(entries[0].Summary, secretChange))
	}
	secret := `[{"l":"Password","o":"","n":"` + secretChange + `"}]`
	for _, c := range []struct {
		name, want, changes string
		fields              []string
	}{
		{"entered", "geheim*", secret, []string{"proxy_host", "p.example", "proxy_user", "u", "proxy_password", "geheim"}},
		{"port changed", "geheim*", `[{"l":"Port","o":"1","n":"2"}]`, []string{"proxy_host", "p.example", "proxy_user", "u", "proxy_port", "2", "proxy_password", ""}},
		{"everything else back", "geheim*", "null", []string{"proxy_host", "p.example", "proxy_user", "u", "proxy_password", ""}},
		{"entered again", "neu*", secret, []string{"proxy_host", "p.example", "proxy_user", "u", "proxy_password", "neu"}},
		{"other host", "", `[{"l":"Host","o":"p","n":"q"}]`, []string{"proxy_host", "q.example", "proxy_user", "u", "proxy_password", ""}},
		{"unchanged", "none", "null", []string{"proxy_host", "q.example", "proxy_user", "u", "proxy_password", ""}},
	} {
		if got := save(c.changes, c.fields...); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	save(secret, "proxy_host", "p.example", "proxy_password", "geheim")
	if body := env.do(t, http.MethodGet, "/settings?tab=extra", "admin", nil).Body.String(); strings.Contains(body, "geheim") || !strings.Contains(body, "proxy_password") {
		t.Error("the page must name the drafted secret without its value")
	}
}
