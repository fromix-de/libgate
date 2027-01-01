package webui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/validate"
)

// TestInvalidSettingsAreNotDrafted: every tab refuses a wrong value when it
// is saved in the draft, names the field and changes nothing.
func TestInvalidSettingsAreNotDrafted(t *testing.T) {
	env := newTestEnv(t)
	before := env.server.Settings.Common()
	for _, c := range []struct{ path, field, value, label, reason string }{
		{"/settings/display", "page_size", "0", "Entries per page", "between 1 and 1000"},
		{"/settings/display", "page_size", "many", "Entries per page", "whole number"},
		{"/settings/retention", "audit_days", "5", "Audit log", "between 90"},
		{"/settings/approvals", "default_ttl", "soon", "", "duration"},
		{"/settings/passwords", "min_password_length", "0", "", "between"},
		{"/settings/passwords", "session_idle", "721", "Sign out when idle", "between 1 and 720"},
		{"/settings/passwords", "session_max", "9223372036854775807", "Longest session", "between 1 and 168"},
		{"/settings/directory", "servers", "ldap://dc1", "Servers", "host name"},
		{"/settings/web", "web_listen", "192.0.2.300:1", "", "a port or an IP address"},
		{"/settings/backup/schedule", "keep", "0", "", "between 1 and"},
		{"/settings/documentation", "operator", strings.Repeat("x", 201), "", "At most 200"},
	} {
		form := url.Values{"page_size": {"50"}, "live_rows": {"100"}, "dns_resolver": {"127.0.0.1"}, "dns_port": {"53"},
			"default_language": {before.UI.DefaultLanguage}, "timezone": {"UTC"}, "min_password_length": {"12"},
			"session_idle": {"15"}, "session_max": {"8"},
			"ttl_choices": {"1h"}, "default_ttl": {"0"}, "max_custom_ttl": {"24h"}, "log_days": {"30"}, "stats_days": {"30"},
			"audit_days": {"0"}, "time": {"02:00"}, "keep": {"7"}, "_draft": {"1"}, "_title": {"T"}}
		form.Set(c.field, c.value)
		r := env.post(t, c.path, form)
		if body := r.Body.String(); r.Code != http.StatusBadRequest || !strings.Contains(body, c.label) || !strings.Contains(body, c.reason) {
			t.Errorf("%s %s=%.20q: %d %s", c.path, c.field, c.value, r.Code, r.Header().Get("Location"))
		}
	}
	if entries, err := env.server.Store.Q().Draft(context.Background()); err != nil || len(entries) != 0 {
		t.Errorf("draft: %+v, %v", entries, err)
	}
	if after := env.server.Settings.Common(); after.UI.PageSize != before.UI.PageSize || after.Web.Listen != before.Web.Listen {
		t.Error("a check changed the settings")
	}
}

// TestRuleTexts: every rule has a text, every field label exists.
func TestRuleTexts(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, language := range []string{"de", "en"} {
		tr := catalog.Translator(language)
		for _, rule := range validate.Rules() {
			if key := "value." + rule; tr.T(key) == key {
				t.Errorf("%s: %s missing", language, key)
			}
		}
		for _, key := range fieldLabels {
			if tr.T(key) == key {
				t.Errorf("%s: %s missing", language, key)
			}
		}
	}
}
