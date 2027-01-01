package webui

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/activate"
	"github.com/fromix-de/libgate/settings"
)

var errTest = errors.New("refused by the product")

func TestProductPageInTheLayout(t *testing.T) {
	env := newTestEnv(t)
	if response := env.do(t, http.MethodGet, "/hello", "", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", response.Code)
	}
	response := env.do(t, http.MethodGet, "/hello", "viewer", nil, "test_theme=dark")
	if response.Code != http.StatusOK || response.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
		t.Fatalf("viewer: %d, policy %q", response.Code, response.Header().Get("Content-Security-Policy"))
	}
	body := response.Body.String()
	for _, want := range []string{`data-theme="dark"`, "<p>Hello viewer</p>", `src="/static/logo.svg" width="200" height="40"`,
		`href="/static/favicon.svg" type="image/svg&#43;xml"`, `data-theme-toggle="test_theme"`, `href="/hello" class="active"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page misses %s", want)
		}
	}
	if strings.Contains(body, `href="/users"`) {
		t.Error("viewer sees an entry for administrators")
	}
	env.status = activate.Status{LastError: "syntax error in line 3", ErrorAt: time.Now()}
	if body := env.do(t, http.MethodGet, "/hello", "viewer", nil).Body.String(); !strings.Contains(body, "syntax error in line 3") {
		t.Error("failed activation not shown")
	}
}

func TestStaticFilesOfCoreAndProduct(t *testing.T) {
	env := newTestEnv(t)
	for path, want := range map[string]string{"theme.css": ":root{}", "logo.svg": "<svg/>"} {
		if body := env.do(t, http.MethodGet, "/static/"+path, "viewer", nil).Body.String(); body != want {
			t.Errorf("%s = %q", path, body)
		}
	}
	if body := env.do(t, http.MethodGet, "/static/app.css", "viewer", nil).Body.String(); body == "product" || body == "" {
		t.Error("product replaced the stylesheet of the core")
	}
}

func TestProductErrorsAndTokens(t *testing.T) {
	env := newTestEnv(t)
	if response := env.do(t, http.MethodPost, "/hello", "admin", url.Values{}); response.Code != http.StatusForbidden {
		t.Fatalf("missing token: %d", response.Code)
	}
	if location := env.post(t, "/hello", url.Values{}).Header().Get("Location"); location != "/hello?err=bad_password" {
		t.Errorf("location = %q", location)
	}
}

func TestSettingsTabs(t *testing.T) {
	env := newTestEnv(t)
	for tab, want := range map[string]string{TabDisplay: "product_footer", TabRetention: "audit_days", TabWeb: "web_listen", "extra": "extra=stored", TabNotifications: "recipients",
		TabBackup: "testgate.db", TabFile: "/var/extra"} {
		response := env.do(t, http.MethodGet, "/settings?tab="+tab, "admin", nil)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), want) {
			t.Errorf("tab %s: %d, %q missing", tab, response.Code, want)
		}
	}
	response := env.post(t, "/settings/extra", url.Values{"value": {"7"}})
	if response.Code != http.StatusSeeOther || env.saved != "7" {
		t.Fatalf("save: %d, saved %q", response.Code, env.saved)
	}
	env.saveErr = errors.New("value too large")
	response = env.post(t, "/settings/extra", url.Values{"value": {"8"}})
	if body := response.Body.String(); response.Code != http.StatusBadRequest || !strings.Contains(body, "value too large") || !strings.Contains(body, "extra=8") {
		t.Errorf("failed save: %d", response.Code)
	}
	env.saveErr = settings.ErrChangedOnDisk
	if response := env.post(t, "/settings/extra", url.Values{}); !strings.Contains(response.Body.String(), "settings.changed_on_disk") {
		t.Error("edit by hand not reported")
	}
	if response := env.post(t, "/settings/unknown", url.Values{}); response.Code != http.StatusNotFound {
		t.Errorf("unknown tab: %d", response.Code)
	}
}

func TestLastAdministratorStays(t *testing.T) {
	env := newTestEnv(t)
	admin, err := env.server.Store.Q().UserByName(t.Context(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	target := "/users/" + strconv.FormatInt(admin.ID, 10)
	if location := env.post(t, target, url.Values{"role": {"viewer"}}).Header().Get("Location"); location != "/users?err=last_admin" {
		t.Errorf("location = %q", location)
	}
}
