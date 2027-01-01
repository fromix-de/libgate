package webui

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/fromix-de/libgate/config"
)

// menuGroups returns the paths of the settings menu per heading and the
// headings that are unfolded.
func menuGroups(page string) (groups map[string][]string, open []string) {
	groups = map[string][]string{}
	link := regexp.MustCompile(`href="([^"]*)"`)
	for _, m := range regexp.MustCompile(`(?s)<details class="settings-group"( open)?>\s*<summary><span>([^<]*)</span>(.*?)</details>`).FindAllStringSubmatch(page, -1) {
		groups[m[2]] = []string{}
		for _, l := range link.FindAllStringSubmatch(m[3], -1) {
			groups[m[2]] = append(groups[m[2]], l[1])
		}
		if m[1] != "" {
			open = append(open, m[2])
		}
	}
	return groups, open
}

func TestSettingsMenuGroups(t *testing.T) {
	env := testEnvWithModules(t, map[string]config.ModuleConfig{"testpage": {Enabled: true}})
	page := func(path string) string { return env.do(t, http.MethodGet, path, "admin", nil).Body.String() }
	groups, open := menuGroups(page("/settings"))
	for name, want := range map[string][]string{
		"Network":               {"/settings?tab=extra"},
		"Security":              {"/modules/testpage/", "/settings?tab=web"},
		"Users":                 {"/users", "/settings?tab=directory"},
		"Notifications":         {"/settings?tab=notifications"},
		"Approvals and display": {"/settings?tab=approvals", "/settings?tab=display"},
		"Operation":             {"/settings?tab=backup", "/settings?tab=retention", "/documentation", "/settings?tab=file"},
	} {
		if !slices.Equal(groups[name], want) {
			t.Errorf("group %s: %v, want %v", name, groups[name], want)
		}
	}
	if len(groups) != 6 || len(open) != 0 {
		t.Errorf("groups %v, open on the overview: %v", groups, open)
	}
	for path, want := range map[string]string{"/settings?tab=backup": "Operation", "/users": "Users", "/documentation": "Operation", "/modules/testpage/": "Security"} {
		if _, open := menuGroups(page(path)); !slices.Equal(open, []string{want}) {
			t.Errorf("%s: open %v, want %s", path, open, want)
		}
	}
	// A folded group shows that one of its pages has an entry in the draft.
	env.post(t, "/settings/extra", url.Values{"value": {"v"}, "_draft": {"1"}, "_title": {"Extra"}, "_back": {"/settings?tab=extra"}, "_changes": {`[{"l":"Value","o":"stored","n":"v"}]`}})
	if !regexp.MustCompile(`<summary><span>Network</span><span class="draft-dot"`).MatchString(page("/users")) {
		t.Error("draft not marked at the folded group")
	}
}

// TestDocumentationDetails: the details of the operator stand on the page of
// the documentation in the settings and go through the draft.
func TestDocumentationDetails(t *testing.T) {
	env := newTestEnv(t)
	if r := env.do(t, http.MethodGet, "/settings?tab=documentation", "admin", nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/documentation" {
		t.Errorf("former address: %d %s", r.Code, r.Header().Get("Location"))
	}
	env.post(t, "/settings/documentation", url.Values{"operator": {"Office"}, "_draft": {"1"}, "_title": {"Details"}, "_back": {"/documentation"}, "_changes": {`[{"l":"Operator","o":"","n":"Office"}]`}})
	body := env.do(t, http.MethodGet, "/documentation", "admin", nil).Body.String()
	for _, want := range []string{`name="operator"`, `class="draft-bar"`, "data-settings-save", `class="settings-menu"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	env.post(t, "/settings/activate", url.Values{})
	if got := env.server.Settings.Common().Documentation.Operator; got != "Office" {
		t.Errorf("operator = %q", got)
	}
}
