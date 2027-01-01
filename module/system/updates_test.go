package system

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
)

// fakeUpdates plays gatectl for the updates page: it records the requests
// and answers with a fixed state.
type fakeUpdates struct {
	requests []gatectl.Request
	state    gatectl.UpdateState
	fail     error
}

func (f *fakeUpdates) Call(_ context.Context, r gatectl.Request) (gatectl.Response, error) {
	f.requests = append(f.requests, r)
	if f.fail != nil {
		return gatectl.Response{}, f.fail
	}
	switch r.Op {
	case gatectl.OpUpdateState, gatectl.OpUpdateCheck:
		st := f.state
		return gatectl.Response{Update: &st}, nil
	case gatectl.OpUpdateLatest:
		return gatectl.Response{Update: &gatectl.UpdateState{Latest: f.state.Latest}}, nil
	}
	return gatectl.Response{Message: gatectl.Plain("ok")}, nil
}

// last returns the last request that was not a read of the state, which
// the page sends after each change.
func (f *fakeUpdates) last() gatectl.Request {
	for _, v := range slices.Backward(f.requests) {
		if v.Op != gatectl.OpUpdateState {
			return v
		}
	}
	return gatectl.Request{}
}

type viewCapture struct {
	german
	view view
}

func (c *viewCapture) RenderPage(_ http.ResponseWriter, _ *http.Request, _ string, _ *template.Template, data any) {
	c.view, _ = data.(view)
}

func (*viewCapture) Location() *time.Location                                         { return time.UTC }
func (*viewCapture) RenderChanges(http.ResponseWriter, *http.Request, module.Outcome) {}

type updatesEnv struct {
	t     *testing.T
	db    *store.Store
	sys   *fakeUpdates
	p     *page
	pages *viewCapture
}

func newUpdatesEnv(t *testing.T) *updatesEnv {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), time.Second, store.Schema{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &updatesEnv{t: t, db: db, sys: &fakeUpdates{}, pages: &viewCapture{}}
	e.p = &page{client: &tracker{caller: e.sys}, importDir: t.TempDir(), env: module.Env{Product: "patchgate",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Store: db, Pages: e.pages,
		Reauthenticate: func(*http.Request, string) error { return nil },
		Audit:          func(*http.Request, string, string) error { return nil },
	}}
	return e
}

func (e *updatesEnv) post(path string, form url.Values) view {
	e.t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/modules/system/"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.pages.view = view{}
	if path == "updates/source" {
		e.p.saveSource(httptest.NewRecorder(), r)
		return e.pages.view
	}
	for _, spec := range e.p.changes() {
		if spec.path == path {
			e.p.change(httptest.NewRecorder(), r, spec)
			return e.pages.view
		}
	}
	e.t.Fatalf("no route %s", path)
	return view{}
}

func (e *updatesEnv) meta(key, value string) {
	e.t.Helper()
	if err := e.db.Q().SetMeta(context.Background(), key, value); err != nil {
		e.t.Fatal(err)
	}
}

func TestUpdateCheckRequests(t *testing.T) {
	e := newUpdatesEnv(t)
	v := e.post("updates/check", url.Values{"source": {"upload"}, "kind": {"system"}})
	if r := e.sys.last(); r.Op != gatectl.OpUpdateCheck || r.Update != nil {
		t.Errorf("upload check sent %+v", r)
	}
	if v.Update == nil {
		t.Error("check result not shown")
	}

	// Online is switched off by default: no request reaches gatectl.
	for _, path := range []string{"updates/search", "updates/fetch"} {
		e.sys.requests = nil
		v = e.post(path, url.Values{"kind": {"product"}})
		if v.ErrorKey != "flash.invalid_input" || e.sys.last().Op != "" {
			t.Errorf("%s while switched off: %q, requests %+v", path, v.ErrorKey, e.sys.requests)
		}
	}

	e.meta(metaOnline, "1")
	e.post("updates/search", nil)
	if r := e.sys.last(); r.Op != gatectl.OpUpdateSearch || r.Update == nil || r.Update.Product != "patchgate" ||
		r.Update.URL != "https://github.com/fromix-de/patchgate/releases/latest/download" {
		t.Errorf("search with default source: %+v", r)
	}
	e.meta(metaURL, "https://mirror.example/fromix")
	e.post("updates/fetch", url.Values{"kind": {"system"}})
	if r := e.sys.last(); r.Op != gatectl.OpUpdateFetch || r.Update.Kind != "system" || r.Update.URL != "https://mirror.example/fromix" {
		t.Errorf("fetch sent %+v", r)
	}
	e.post("updates/test", nil)
	if r := e.sys.last(); r.Op != gatectl.OpUpdateTest || r.Update.URL != "https://mirror.example/fromix" {
		t.Errorf("test sent %+v", r)
	}

	e.post("updates/install", url.Values{"password": {"pw"}})
	if r := e.sys.last(); r.Op != gatectl.OpUpdateStart {
		t.Errorf("install sent %+v", r)
	}
	e.post("updates/restore", url.Values{"password": {"pw"}})
	if r := e.sys.last(); r.Op != gatectl.OpUpdateRestore {
		t.Errorf("restore sent %+v", r)
	}
	e.post("updates/discard", nil)
	if r := e.sys.last(); r.Op != gatectl.OpUpdateDiscard {
		t.Errorf("discard sent %+v", r)
	}
	e.post("updates/way", url.Values{"mirror": {" https://cdn.openbsd.org/pub/OpenBSD "}, "proxy_host": {"proxy.example.org"},
		"proxy_port": {"3128"}, "proxy_user": {"svc"}, "password": {"pw"}})
	if r := e.sys.last(); r.Setting == nil || r.Setting.Kind != gatectl.SettingSource || r.Setting.Mirror != "https://cdn.openbsd.org/pub/OpenBSD" ||
		*r.Setting.Proxy != (gatectl.UpdateProxy{Host: "proxy.example.org", Port: 3128, User: "svc", HasPassword: true}) {
		t.Errorf("way sent %+v", r.Setting)
	}
	if text := describe(gatectl.Request{Setting: &gatectl.Setting{Kind: gatectl.SettingSource, Proxy: &gatectl.UpdateProxy{Host: "h.example", Port: 1,
		User: "u", Password: "geheim"}}}); strings.Contains(text, "geheim") || !strings.Contains(text, "h.example:1 u") {
		t.Errorf("audit text %q", text)
	}
	if v := e.post("updates/way", url.Values{"mirror": {"https://x/y"}, "proxy_host": {"proxy.example.org"}, "proxy_port": {"x"}, "password": {"pw"}}); v.ErrorKey != "flash.invalid_input" {
		t.Errorf("invalid port: %q", v.ErrorKey)
	}

	e.p.env.Reauthenticate = func(*http.Request, string) error { return errors.New("wrong") }
	e.sys.requests = nil
	if v := e.post("updates/install", url.Values{"password": {"bad"}}); v.ErrorKey == "" {
		t.Errorf("install with wrong password: %q", v.ErrorKey)
	}
	for _, r := range e.sys.requests {
		if r.Op == gatectl.OpUpdateStart {
			t.Error("install started despite the wrong password")
		}
	}
}

func TestSaveSource(t *testing.T) {
	e := newUpdatesEnv(t)
	if src := e.p.source(context.Background()); src.Online || src.Interval != intervalDaily || src.URL != "https://github.com/fromix-de/patchgate/releases/latest/download" {
		t.Errorf("default source %+v", src)
	}
	v := e.post("updates/source", url.Values{"online": {"1"}, "interval": {"weekly"}, "url": {"https://mirror.example/fromix/"}})
	if v.MessageKey != "system.update_source_saved" {
		t.Errorf("save: %+v", v)
	}
	if src := e.p.source(context.Background()); !src.Online || src.Interval != "weekly" || src.URL != "https://mirror.example/fromix" {
		t.Errorf("saved source %+v", src)
	}
	for _, bad := range []string{"ftp://x/y", "https://u:p@x/y", "https://x/y?a=b", "relative/path", ""} {
		if v := e.post("updates/source", url.Values{"online": {"1"}, "interval": {"daily"}, "url": {bad}}); v.ErrorKey != "system.update_url_invalid" {
			t.Errorf("%q accepted", bad)
		}
	}
	if v := e.post("updates/source", url.Values{"interval": {"yearly"}, "url": {"https://mirror.example/fromix"}}); v.ErrorKey != "flash.invalid_input" {
		t.Errorf("unknown interval: %q", v.ErrorKey)
	}
	e.post("updates/source", url.Values{"interval": {"off"}, "url": {"https://mirror.example/fromix"}})
	if e.p.source(context.Background()).Online {
		t.Error("online source not switched off")
	}
}

func TestUpload(t *testing.T) {
	e := newUpdatesEnv(t)
	send := func(query, body string) int {
		r := httptest.NewRequest(http.MethodPost, "/modules/system/updates/upload?"+query, strings.NewReader(body))
		w := httptest.NewRecorder()
		e.p.upload(w, r)
		return w.Code
	}
	for _, bad := range []string{"name=../x", "name=.hidden", "name=", "name=a%2Fb"} {
		if code := send(bad, "x"); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code := send("name=old.tgz", "old"); code != http.StatusNoContent {
		t.Fatalf("upload: %d", code)
	}
	if code := send("name=SHA256.sig&first=1", "sig"); code != http.StatusNoContent {
		t.Fatalf("first upload: %d", code)
	}
	if code := send("name=patchgate-openbsd-amd64.tar.gz", "archive"); code != http.StatusNoContent {
		t.Fatalf("second upload: %d", code)
	}
	if code := send("name=SHA256.sig", "sig2"); code != http.StatusNoContent {
		t.Fatalf("repeated upload: %d", code)
	}
	entries, _ := os.ReadDir(e.p.importDir)
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	if strings.Join(names, " ") != "SHA256.sig patchgate-openbsd-amd64.tar.gz" {
		t.Errorf("import directory holds %v", names)
	}
	if data, _ := os.ReadFile(filepath.Join(e.p.importDir, "SHA256.sig")); string(data) != "sig2" {
		t.Errorf("replaced file holds %q", data)
	}
	e.sys.fail = errors.New("gatectl missing")
	if code := send("name=x.tgz", "x"); code != http.StatusServiceUnavailable {
		t.Errorf("upload without gatectl: %d", code)
	}
}

func TestDailyCheck(t *testing.T) {
	e := newUpdatesEnv(t)
	ctx := context.Background()
	e.sys.state.Latest = &gatectl.UpdateLatest{Product: "patchgate", Version: "1.3.0", Installed: "1.2.0", Newer: true,
		Patches: 2, Packages: 1, Checked: time.Now()}

	e.p.checkLatest(ctx)
	if len(e.sys.requests) != 0 {
		t.Fatal("daily check ran while the online source is off")
	}
	if tile := e.p.updatesTile(ctx); tile.Status != "off" {
		t.Errorf("tile while off: %+v", tile)
	}

	e.meta(metaOnline, "1")
	if tile := e.p.updatesTile(ctx); len(tile.Texts) != 1 || tile.Texts[0].Key != "system.update_tile_unchecked" {
		t.Errorf("tile before the first check: %+v", tile)
	}
	e.p.checkLatest(ctx)
	if r := e.sys.last(); r.Op != gatectl.OpUpdateLatest || r.Update.Product != "patchgate" || r.Actor != "system" {
		t.Errorf("daily check sent %+v", r)
	}
	events, err := e.db.Q().SystemEvents(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(events) != 1 || events[0].Kind != store.EventUpdate || events[0].Detail != "patchgate 1.3.0, syspatch 2, pkg_add 1" {
		t.Errorf("system events %+v %v", events, err)
	}
	tile := e.p.updatesTile(ctx)
	if tile.Status != "warn" || len(tile.Lines) != 1 || tile.Lines[0] != "patchgate 1.3.0" {
		t.Errorf("tile with updates: %+v", tile)
	}

	e.sys.state.Latest = &gatectl.UpdateLatest{Product: "patchgate", Version: "1.3.0", Installed: "1.3.0", Checked: time.Now()}
	e.p.checkLatest(ctx)
	if tile := e.p.updatesTile(ctx); tile.Status != "ok" {
		t.Errorf("tile when current: %+v", tile)
	}
	e.sys.state.Latest = &gatectl.UpdateLatest{Areas: []gatectl.UpdateArea{{Kind: "system", Error: gatectl.Plain("Systemkorrekturen nicht ermittelbar")}}, Checked: time.Now()}
	e.p.checkLatest(ctx)
	if tile := e.p.updatesTile(ctx); tile.Status != "warn" || tile.StatusKey != "system.update_tile_failed" {
		t.Errorf("tile after a failed check: %+v", tile)
	}
	var stored gatectl.UpdateLatest
	data, _ := e.db.Q().GetMeta(ctx, metaLatest)
	if json.Unmarshal([]byte(data), &stored) != nil || !stored.Failed() {
		t.Errorf("stored result %q", data)
	}
}

func TestUpdateRows(t *testing.T) {
	keys := func(l *gatectl.UpdateLatest) string {
		var out []string
		for _, r := range updateRows(l) {
			out = append(out, strings.TrimSpace(fmt.Sprint(r.Kind, ":", strings.TrimPrefix(r.Key, "system.update_"), " ", r.Arg)))
		}
		return strings.Join(out, ", ")
	}
	areas := []gatectl.UpdateArea{{Kind: "product"}, {Kind: "system"}, {Kind: "packages", Error: gatectl.Plain("x")}}
	for want, l := range map[string]*gatectl.UpdateLatest{
		"product:tile_unchecked <nil>, system:tile_unchecked <nil>, packages:tile_unchecked <nil>": nil,
		"product:available 1.3.0, system:available 5, packages:tile_failed <nil>":                  {Newer: true, Version: "1.3.0", Patches: 5, Areas: areas},
		"product:tile_current <nil>, system:tile_current <nil>, packages:tile_failed <nil>":        {Version: "1.3.0", Areas: areas},
	} {
		if got := keys(l); got != want {
			t.Errorf("rows %q, want %q", got, want)
		}
	}
}

func TestSearchDue(t *testing.T) {
	e := newUpdatesEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	due := func(interval string, tried time.Duration, l *gatectl.UpdateLatest) bool {
		t.Helper()
		e.meta(metaInterval, interval)
		e.meta(metaTried, now.Add(-tried).Format(time.RFC3339))
		if err := e.p.keepLatest(ctx, l); err != nil {
			t.Fatal(err)
		}
		return e.p.searchDue(ctx, now)
	}
	if e.p.searchDue(ctx, now) {
		t.Error("due while switched off")
	}
	e.meta(metaOnline, "1")
	if !e.p.searchDue(ctx, now) {
		t.Error("first search not due")
	}
	good, bad := &gatectl.UpdateLatest{Checked: now}, &gatectl.UpdateLatest{Checked: now, Areas: []gatectl.UpdateArea{{Kind: "system", Error: gatectl.Plain("x")}}}
	day := 24 * time.Hour
	for _, c := range []struct {
		interval string
		tried    time.Duration
		last     *gatectl.UpdateLatest
		want     bool
	}{
		{"off", 400 * day, good, false}, {"hourly", 59 * time.Minute, good, false}, {"hourly", time.Hour, good, true},
		{"daily", 23 * time.Hour, good, false}, {"daily", day, good, true}, {"weekly", 6 * day, good, false}, {"weekly", 7 * day, good, true},
		{"monthly", 29 * day, good, false}, {"monthly", 31 * day, good, true},
		{"monthly", 23 * time.Hour, bad, false}, {"monthly", day, bad, true}, {"hourly", time.Hour, bad, true},
		{"daily", -time.Hour, good, true}, // the clock was set back
	} {
		if got := due(c.interval, c.tried, c.last); got != c.want {
			t.Errorf("%s after %s: %v", c.interval, c.tried, got)
		}
	}
}

func TestUpdateFingerprint(t *testing.T) {
	start := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	running := &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "running", Step: gatectl.Plain("a"), Started: start}}
	step := &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "running", Step: gatectl.Plain("b"), Started: start}}
	done := &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "done", Started: start}}
	seen := map[string]bool{}
	for _, st := range []*gatectl.UpdateState{nil, {}, running, step, done, {Job: running.Run}, {Job: running.Run, Run: done.Run}} {
		seen[updateFingerprint(st)] = true
	}
	if len(seen) != 5 { // nil and an empty state are the same
		t.Errorf("fingerprints %v", seen)
	}
}

// TestUpdatesPage renders the page in each state: verified texts are
// escaped, the installation is offered only with something to install,
// and a running update reloads the page.
func TestUpdatesPage(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	render := func(v view) string {
		t.Helper()
		var out bytes.Buffer
		if err := updatesTmpl.Execute(&out, webui.Page{L: catalog.Translator("de"), CSRF: "token", Data: v,
			User: store.User{Username: "admin", Roles: store.RolesOf(store.RoleAdmin)}}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	has := func(name, page string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(page, w) {
				t.Errorf("%s: misses %q", name, w)
			}
		}
	}
	hasNot := func(name, page string, unwanted ...string) {
		t.Helper()
		for _, w := range unwanted {
			if strings.Contains(page, w) {
				t.Errorf("%s: contains %q", name, w)
			}
		}
	}

	product := render(view{Product: "patchgate", Update: &gatectl.UpdateState{Mirror: "https://cdn.openbsd.org/pub/OpenBSD",
		Plan: &gatectl.UpdatePlan{Kind: "product", Product: "patchgate", From: "1.2.0", To: "1.3.0",
			Notes: "# 1.3.0\n<script>alert(1)</script>", Key: "fromix-patchgate-1.pub", Checked: now},
		Restore: &gatectl.UpdateRestore{Product: "patchgate", Version: "1.1.0", Backup: "/var/backups/patchgate/patchgate-20261201-100000.tgz", Saved: now}}})
	has("product", product, "1.3.0", "fromix-patchgate-1.pub", `action="/modules/system/updates/install"`,
		"&lt;script&gt;", `action="/modules/system/updates/restore"`, "patchgate-openbsd-amd64.tar.gz", `value="https://cdn.openbsd.org/pub/OpenBSD"`)
	hasNot("product", product, "<script>alert", "data-poll")

	patches := render(view{Update: &gatectl.UpdateState{Plan: &gatectl.UpdatePlan{Kind: "system", Key: "openbsd-80-syspatch.pub",
		Items:    []gatectl.UpdateItem{{Name: "001_ssl", Notes: "In libssl"}, {Name: "002_kernel", NotesURL: "https://www.openbsd.org/errata80.html"}},
		Warnings: []gatectl.Text{gatectl.Plain("003_x ist bereits installiert und wird übergangen")}, Checked: now}}})
	has("patches", patches, "001_ssl", "In libssl", "errata80.html", "bereits installiert", `action="/modules/system/updates/install"`)

	packages := render(view{Update: &gatectl.UpdateState{Plan: &gatectl.UpdatePlan{Kind: "packages",
		Items: []gatectl.UpdateItem{{Name: "squid", From: "7.1", To: "7.2"}}, Checked: now}}})
	has("packages", packages, "squid", "7.1 → 7.2")

	nothing := render(view{Update: &gatectl.UpdateState{Plan: &gatectl.UpdatePlan{Kind: "system", Source: "online", Checked: now}}})
	has("nothing", nothing, "Keine Aktualisierungen verfügbar")
	hasNot("nothing", nothing, `action="/modules/system/updates/install"`)

	running := render(view{Fingerprint: "running|x|t", Update: &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "running",
		Summary: gatectl.Plain("patchgate 1.2.0 durch 1.3.0 ersetzen"), Step: gatectl.Plain("patchgate 1.3.0 installieren"), Started: now}}})
	has("running", running, `data-poll="/modules/system/updates/state"`, `data-poll-value="running|x|t"`, "patchgate 1.3.0 installieren")

	failed := render(view{Update: &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "failed", Summary: gatectl.Plain("s"), Error: gatectl.Plain("patchgate läuft nicht"),
		Restored: true, Log: "$ ksh install.sh", Started: now, Finished: now}}})
	has("failed", failed, "patchgate läuft nicht", "automatisch wiederhergestellt", "$ ksh install.sh")
	hasNot("failed", failed, "data-poll")

	reboot := render(view{Update: &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "done", Summary: gatectl.Plain("2 Systemkorrekturen installieren"), Reboot: true,
		Started: now, Finished: now}}})
	has("reboot", reboot, "Neustart", `action="/modules/system/services/power"`, `value="reboot"`)

	offline := render(view{Source: updateSource{URL: "https://github.com/fromix-de/patchgate/releases/latest/download"}})
	has("offline", offline, "Online-Abruf ist ausgeschaltet", `value="https://github.com/fromix-de/patchgate/releases/latest/download"`)
	hasNot("offline", offline, `action="/modules/system/updates/search"`, `name="kind" value="product"`)

	online := render(view{Source: updateSource{Online: true, URL: "https://x/y", Interval: "weekly"}, ParentHost: "proxy.example.org", ParentPort: 3128,
		Update: &gatectl.UpdateState{Proxy: &gatectl.UpdateProxy{User: "svc", HasPassword: true}},
		Latest: &gatectl.UpdateLatest{Product: "patchgate", Version: "1.3.0", Newer: true, Patches: 1, Packages: 1, Checked: now, Items: []gatectl.UpdateItem{
			{Kind: "system", Name: "016_tcpsack", Summary: "kernel", Date: "2026-11-14", Class: "security", Kernel: true, Notes: "SACK <b>"},
			{Kind: "packages", Name: "squid", From: "7.8", To: "7.9", Summary: "WWW proxy", Service: "squid", Homepage: "https://www.squid-cache.org/", Size: 3 << 20},
		}}})
	has("online", online, `action="/modules/system/updates/search"`, `name="kind" value="product"`, `name="kind" value="system"`, `name="kind" value="packages"`,
		"1.3.0", "016_tcpsack", "Sicherheit", "nicht signiert", "2026-11-14", "Neustart des Systems erforderlich", "SACK &lt;b&gt;",
		"7.8 → 7.9", "Dienst squid wird neu gestartet", "https://www.squid-cache.org/", "3072 KB", `value="weekly" selected`,
		`data-fill-proxy_host="proxy.example.org"`, `data-fill-proxy_port="3128"`)

	rebooted := render(view{Source: updateSource{Online: true}, Update: &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "done", Kind: "system", Rebooted: true, Started: now, Finished: now}},
		Latest: &gatectl.UpdateLatest{Product: "patchgate", Checked: now, Areas: []gatectl.UpdateArea{
			{Kind: "product", Installed: gatectl.Plain("1.0.0"), Note: gatectl.Textf("no release of %s is published at %s", "patchgate", "https://x/y")},
			{Kind: "system", Installed: gatectl.Textf("OpenBSD %s, last patch %s", "8.0", "043_unbound1263")},
			{Kind: "packages", Error: gatectl.Plain("Spiegel antwortet nicht")}}}})
	has("rebooted", rebooted, "seitdem neu gestartet", "1.0.0", "Unter https://x/y ist kein Release von patchgate",
		"OpenBSD 8.0, zuletzt 043_unbound1263", `class="badge ok"`, "Prüfung fehlgeschlagen", "Spiegel antwortet nicht")
	hasNot("rebooted", rebooted, `value="reboot"`, "Ein neuer Kernel", "Laufende Programme")

	search := render(view{Fingerprint: "f", Source: updateSource{Online: true}, Update: &gatectl.UpdateState{Job: &gatectl.UpdateRun{State: "running", Kind: gatectl.JobSearch,
		Step: gatectl.Plain("Suche nach Systemkorrekturen"), Started: now}}})
	has("search", search, "Suche nach Systemkorrekturen", `data-poll-value="f"`, `<button class="primary" disabled>`)
	fetch := render(view{Update: &gatectl.UpdateState{Job: &gatectl.UpdateRun{State: "failed", Kind: "system", Error: gatectl.Plain("Spiegel nicht erreichbar"), Started: now}}})
	has("fetch", fetch, "Aktualisierungen herunterladen", "Spiegel nicht erreichbar")
	hasNot("fetch", fetch, "data-poll-value")
}
