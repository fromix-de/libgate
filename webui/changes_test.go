package webui

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestActivationDetailsReadBack(t *testing.T) {
	for _, r := range []activationResult{{}, {Applied: []string{"A", "B"}}, {Failed: "C", Error: "no"}, {Applied: []string{"A"}, Failed: "C", Error: "no"}} {
		applied, failed := parseActivation(activationDetails(r))
		want := ""
		if r.Failed != "" {
			want = r.Failed + ": " + r.Error
		}
		if !slices.Equal(applied, r.Applied) || failed != want {
			t.Errorf("%+v read as %q, %q", r, applied, failed)
		}
	}
	if applied, failed := parseActivation("refused: x"); applied != nil || failed != "refused: x" {
		t.Errorf("refusal read as %q, %q", applied, failed)
	}
}

// TestChangesWithoutSystemModule: a product without gateOS has the draft
// and the history, but nothing to confirm or take back.
func TestChangesWithoutSystemModule(t *testing.T) {
	env := newTestEnv(t)
	env.post(t, "/settings/extra", url.Values{"value": {"drafted"}, "_draft": {"1"}, "_title": {"Extra title"},
		"_back": {"/settings?tab=extra"}, "_changes": {`[{"l":"Value","o":"stored","n":"drafted"}]`}})
	body := env.do(t, http.MethodGet, changesPath, "admin", nil).Body.String()
	if !strings.Contains(body, `action="/settings/activate"`) || strings.Contains(body, `class="history"`) {
		t.Error("draft not shown or a history before the first activation")
	}
	body = env.post(t, "/settings/activate", url.Values{}).Body.String()
	if !strings.Contains(body, `class="history"`) || strings.Count(body, "Extra title") != 2 || strings.Contains(body, `action="/settings/activate"`) {
		t.Errorf("history after the activation:\n%s", body)
	}
	if strings.Contains(body, "/modules/system/") {
		t.Error("actions of gateOS without gateOS")
	}
}
