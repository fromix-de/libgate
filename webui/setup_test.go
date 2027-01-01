package webui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/store"
)

// setupEnv is a product whose commissioning needs traffic and a confirmation.
func setupEnv(t *testing.T, traffic *bool) *testEnv {
	t.Helper()
	env := newTestEnv(t)
	timeline := func(context.Context, time.Time, time.Time) ([]store.HourCount, error) { return nil, nil }
	var err error
	env.handler, err = env.server.Handler(Extension{
		Routes: func(mux *http.ServeMux) {
			mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
				if _, ok := env.server.StartPage(w, r); ok {
					env.server.Renderer.Render(w, r, http.StatusOK, "hello", "nav.hello", nil)
				}
			})
		},
		Timeline: timeline,
		Setup: &Setup{
			Steps: func(*http.Request, StatusList) ([]SetupStep, any, error) {
				return []SetupStep{{ID: "senders", Kind: SetupAuto, Done: *traffic, Wait: true}, {ID: "firewall", Kind: SetupConfirm}}, "extra", nil
			},
			Traffic: func(context.Context) (bool, error) { return *traffic, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// TestSetupReplacesStartPage checks that administrators see the checklist
// until the required steps are done and that confirmations are recorded.
func TestSetupReplacesStartPage(t *testing.T) {
	traffic := false
	env := setupEnv(t, &traffic)
	page := func(path, user string) string { return env.do(t, http.MethodGet, path, user, nil).Body.String() }
	if body := page("/", "admin"); !strings.Contains(body, "step=senders extra") || !strings.Contains(body, `data-poll="/setup/progress"`) {
		t.Errorf("no checklist: %s", body)
	}
	for _, view := range [][2]string{{"/", "viewer"}, {"/?view=overview", "admin"}} {
		if !strings.Contains(page(view[0], view[1]), "Hello") {
			t.Errorf("%s does not get the start page", view[1])
		}
	}
	if response := env.do(t, http.MethodGet, "/setup", "viewer", nil); response.Code != http.StatusForbidden {
		t.Errorf("viewer opens the checklist: %d", response.Code)
	}
	if got := page("/setup/progress", "admin"); got != "0" {
		t.Errorf("progress = %q, want 0", got)
	}
	traffic = true
	if got := page("/setup/progress", "admin"); got != "1" {
		t.Errorf("progress = %q, want 1", got)
	}
	// Only steps to confirm can be confirmed.
	for _, step := range []string{"senders", "other"} {
		if response := env.post(t, "/setup/"+step, url.Values{"confirm": {"1"}}); response.Code != http.StatusNotFound {
			t.Errorf("confirm %s: %d", step, response.Code)
		}
	}
	env.post(t, "/setup/firewall", url.Values{"confirm": {"1"}})
	audit, err := env.server.Store.Q().ListAudit(t.Context(), store.AuditFilter{}, 0, 1)
	if err != nil || len(audit) != 1 || audit[0].Action != "setup.confirm" || audit[0].Details != "step=firewall" {
		t.Errorf("confirmation not audited: %+v, %v", audit, err)
	}
	if !strings.Contains(page("/", "admin"), "Hello") {
		t.Error("checklist shown although the required steps are done")
	}
	env.post(t, "/setup/firewall", url.Values{"confirm": {"0"}})
	if strings.Contains(page("/", "admin"), "Hello") {
		t.Error("checklist not shown after the confirmation was revoked")
	}
}

// TestProductBadgesAreReused checks that the counts are read once per badgeAge
// and that the last ones stay when they cannot be read.
func TestProductBadgesAreReused(t *testing.T) {
	env := newTestEnv(t)
	now, reads := time.Now(), 0
	var fail error
	env.server.now = func() time.Time { return now }
	env.server.extension.NavBadges = func(context.Context) (map[string]NavBadge, error) {
		reads++
		return map[string]NavBadge{"/log": {Count: reads, Level: "act"}}, fail
	}
	count := func() int { return env.server.productBadges(t.Context())["/log"].Count }
	if count() != 1 || count() != 1 {
		t.Error("counts read again too early")
	}
	now = now.Add(badgeAge)
	if count() != 2 {
		t.Error("old counts reused")
	}
	now, fail = now.Add(badgeAge), errors.New("busy")
	if count() != 2 {
		t.Error("last counts lost after an error")
	}
}

func TestStartPageSum(t *testing.T) {
	translator := newTestEnv(t).server.Catalog.Translator("en")
	page := StartPage{Draft: 2, NoTraffic: true, Status: StatusList{Tiles: []module.Tile{{Status: "warn"}, {Status: "ok"}}}}
	page.Sum(translator, 3, 1)
	if page.System != 3 || page.Tasks != 6 || page.State != "tasks" || !page.NoData {
		t.Errorf("system %d, tasks %d, state %q, no data %t", page.System, page.Tasks, page.State, page.NoData)
	}
}
