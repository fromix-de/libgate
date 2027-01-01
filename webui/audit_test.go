package webui

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

func TestAudit(t *testing.T) {
	env := newTestEnv(t)
	ctx, q := context.Background(), env.server.Store.Q()
	location := env.server.Renderer.Location()
	day := func(d, hour int) time.Time { return time.Date(2026, 3, d, hour, 0, 0, 0, location) }
	add := func(at time.Time, user, action string) {
		t.Helper()
		if err := q.AddAudit(ctx, store.AuditEntry{Time: at, Username: user, RemoteAddr: "192.0.2.1", Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	add(day(1, 23), "alice", "act.first")
	add(day(2, 0), "bob", "act.second")
	add(day(2, 23), "alice", "act.third")
	add(day(3, 0), "alice", "act.fourth")
	for query, want := range map[string]string{
		"":                               "first second third fourth",
		"?from=2026-03-02&to=2026-03-02": "second third",
		"?from=2026-03-02&user=alice":    "third fourth",
		"?to=2026-03-01":                 "first",
		"?from=2026-03-03&to=2026-03-02": "first second third fourth", // invalid: shown without filter
		"?user=nobody":                   "",
	} {
		body := env.do(t, http.MethodGet, "/audit"+query, "audit", nil).Body.String()
		for _, name := range []string{"first", "second", "third", "fourth"} {
			if strings.Contains(body, "act."+name) != strings.Contains(want, name) {
				t.Errorf("%q: %s shown: %v", query, name, strings.Contains(body, "act."+name))
			}
		}
		if invalid := strings.Contains(body, "Invalid period"); invalid != strings.Contains(query, "from=2026-03-03") {
			t.Errorf("%q: invalid = %v", query, invalid)
		}
	}

	response := env.do(t, http.MethodGet, "/audit/export.pdf?from=2026-03-02&user=alice", "audit", nil)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Body.String(), "%PDF-") ||
		!strings.Contains(response.Header().Get("Content-Disposition"), "audit-log-") {
		t.Fatalf("export: %d %v", response.Code, response.Header())
	}
	entries, err := q.ListAudit(ctx, store.AuditFilter{}, 0, 1)
	if err != nil || entries[0].Action != "audit.export" || entries[0].Username != "audit" ||
		!strings.HasPrefix(entries[0].Details, `entries=2 from=2026-03-02 to=- user="alice" sha256=`) {
		t.Errorf("export recorded as %+v, %v", entries, err)
	}
	if code := env.do(t, http.MethodGet, "/audit/export.pdf?from=x", "audit", nil).Code; code != http.StatusBadRequest {
		t.Errorf("invalid export: %d", code)
	}
}

func TestAuditPages(t *testing.T) {
	env := newTestEnv(t)
	ctx, q := context.Background(), env.server.Store.Q()
	size := env.server.conf().UI.PageSize
	for range 2*size + 1 {
		if err := q.AddAudit(ctx, store.AuditEntry{Time: time.Now(), Username: "alice", Action: "act"}); err != nil {
			t.Fatal(err)
		}
	}
	for page, want := range map[string][2]bool{"1": {false, true}, "2": {true, true}, "3": {true, false}, "99": {true, false}} {
		body := env.do(t, http.MethodGet, "/audit?user=alice&page="+page, "admin", nil).Body.String()
		if strings.Contains(body, `rel="prev"`) != want[0] || strings.Contains(body, `rel="next"`) != want[1] {
			t.Errorf("page %s has the wrong links", page)
		}
		if want[0] && !strings.Contains(body, "user=alice") {
			t.Errorf("page %s loses the filter", page)
		}
	}
}
