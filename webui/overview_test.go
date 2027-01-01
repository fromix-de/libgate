package webui

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// The settings open with the overview; the tabs keep their addresses.
func TestSettingsOverview(t *testing.T) {
	env := newTestEnv(t)
	body := env.do(t, "GET", "/settings", "admin", nil).Body.String()
	for _, want := range []string{`class="tiles"`, `href="/users"`, `href="/settings?tab=` + TabNotifications + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %s", want)
		}
	}
	if body := env.do(t, "GET", "/settings?tab="+TabApprovals, "admin", nil).Body.String(); strings.Contains(body, `class="tiles"`) || !strings.Contains(body, `name="dns_port"`) {
		t.Error("tab of the approvals")
	}
	// The address of a page that no longer exists leads to the overview.
	if r := env.do(t, "GET", "/settings?tab=general", "admin", nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/settings" {
		t.Errorf("former page: %d %s", r.Code, r.Header().Get("Location"))
	}
	// Every tile has a page in the menu; without one it would be missing.
	request := httptest.NewRequest("GET", "/settings", nil)
	if tiles := env.server.settingsTiles(request); strings.Count(body, `<li><a class="tile`) != len(tiles) {
		t.Errorf("%d tiles shown, want %d", strings.Count(body, `<li><a class="tile`), len(tiles))
	}
}

// TestAdvancedNamesTheStandard: every field of a form in the folded part
// names its standard, otherwise the heading could not tell what differs.
func TestAdvancedNamesTheStandard(t *testing.T) {
	env := newTestEnv(t)
	part := regexp.MustCompile(`(?s)<details class="advanced".*?</details>`)
	field := regexp.MustCompile(`<(?:input|select|textarea)[^>]*>`)
	for _, path := range []string{"/settings?tab=approvals", "/settings?tab=display", "/settings?tab=notifications", "/settings?tab=backup", "/users"} {
		found := part.FindString(env.do(t, "GET", path, "admin", nil).Body.String())
		fields := field.FindAllString(found, -1)
		if len(fields) == 0 {
			t.Errorf("%s: no advanced settings", path)
		}
		for _, f := range fields {
			if !strings.Contains(f, "data-default=") {
				t.Errorf("%s: %s has no standard", path, f)
			}
		}
	}
}

func TestDNSServerFields(t *testing.T) {
	for _, c := range []struct{ host, port, want string }{
		{"192.0.2.1", "", "192.0.2.1:53"},
		{"192.0.2.1", "5353", "192.0.2.1:5353"},
		{"2001:db8::1", "53", "[2001:db8::1]:53"},
		{"192.0.2.1:53", "", "192.0.2.1:53"},
		{"192.0.2.1", "0", "192.0.2.1:0"},
	} {
		if got := dnsServer(c.host, c.port); got != c.want {
			t.Errorf("dnsServer(%q, %q) = %q, want %q", c.host, c.port, got, c.want)
		}
	}
	if host, port := splitDNSServer("[2001:db8::1]:5353"); host != "2001:db8::1" || port != "5353" {
		t.Errorf("split: %s %s", host, port)
	}
}
