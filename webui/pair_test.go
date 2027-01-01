package webui

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/pairstate"
)

func TestPassiveNodeRefusesTheCommonConfiguration(t *testing.T) {
	env := newTestEnv(t)
	now := time.Now()
	status := &pairstate.Status{Node: "gate2", Partner: "gate1", Management: "192.0.2.11", Paired: true, Shared: []string{"198.51.100.1"},
		Contact: now, Synced: now, Updated: now, Result: string(pairstate.Same)}
	env.server.Pair = func() *pairstate.Status { return status }

	if r := env.post(t, "/hello", url.Values{}); r.Code != http.StatusLocked {
		t.Errorf("form of the product: %d", r.Code)
	}
	if r := env.post(t, "/users", url.Values{"username": {"new"}}); r.Code != http.StatusLocked {
		t.Errorf("new user: %d", r.Code)
	}
	if r := env.post(t, "/settings/backup/schedule", url.Values{}); r.Code != http.StatusLocked {
		t.Errorf("schedule of the backup: %d", r.Code)
	}
	if r := env.post(t, "/settings/draft/discard", url.Values{}); r.Code == http.StatusLocked {
		t.Error("the draft belongs to the node")
	}
	body := env.do(t, "GET", "/hello", "viewer", nil).Body.String()
	if !strings.Contains(body, `class="banner warn"`) || !strings.Contains(body, "//192.0.2.11") {
		t.Error("the passive node does not point to the active one")
	}

	status.Active = true
	if r := env.post(t, "/hello", url.Values{}); r.Code == http.StatusLocked {
		t.Error("the active node refuses a form")
	}
	if strings.Contains(env.do(t, "GET", "/hello", "admin", nil).Body.String(), `class="banner`) {
		t.Error("banner without a problem")
	}
	status.Contact = now.Add(-time.Hour)
	if !strings.Contains(env.do(t, "GET", "/hello", "admin", nil).Body.String(), `class="banner error" role="alert"`) {
		t.Error("missing partner without a banner")
	}
}
