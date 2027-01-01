package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
)

// Updates of the product, the OpenBSD packages and the binary patches.
// The service puts uploaded files into gatectl.ImportDir; everything else,
// the check, the download from an online source and the installation, is
// done by gatectl. The page shows the plan of the last check, which holds
// only verified texts, and follows a running installation.

// Keys of the settings in the meta table of the product database.
const (
	metaOnline   = "update.online"   // "1": online source switched on
	metaURL      = "update.url"      // release directory of the product
	metaInterval = "update.interval" // key of intervals
	metaTried    = "update.tried"    // start of the last regular search (RFC 3339)
	metaLatest   = "update.latest"   // result of the last search (gatectl.UpdateLatest)
)

// Intervals of the regular search.
const (
	intervalOff   = "off" // on request only
	intervalDaily = "daily"
)

var intervals = []string{intervalOff, "hourly", intervalDaily, "weekly", "monthly"}

// nextSearch returns when the regular search is due after a search at last.
func nextSearch(interval string, last time.Time) time.Time {
	switch interval {
	case "hourly":
		return last.Add(time.Hour)
	case "weekly":
		return last.AddDate(0, 0, 7)
	case "monthly":
		return last.AddDate(0, 1, 0)
	}
	return last.Add(24 * time.Hour)
}

// updateSource is the online source of updates.
type updateSource struct {
	Online   bool
	URL      string
	Interval string // one of intervals
}

// defaultURL suggests the releases of the product on GitHub.
func (p *page) defaultURL() string {
	if p.env.Product == "" {
		return ""
	}
	return "https://github.com/fromix-de/" + p.env.Product + "/releases/latest/download"
}

func (p *page) defaultSource() updateSource {
	return updateSource{URL: p.defaultURL(), Interval: intervalDaily}
}

func (p *page) source(ctx context.Context) updateSource {
	s := p.defaultSource()
	db := p.env.Store
	if v, err := db.Q().GetMeta(ctx, metaOnline); err == nil {
		s.Online = v == "1"
	}
	if v, err := db.Q().GetMeta(ctx, metaURL); err == nil && v != "" {
		s.URL = v
	}
	if v, err := db.Q().GetMeta(ctx, metaInterval); err == nil && slices.Contains(intervals, v) {
		s.Interval = v
	}
	return s
}

// wayAction is the form of the mirror and the proxy.
const wayAction = "updates/way"

// updateChanges are the forms of the updates page.
func (p *page) updateChanges() []changeSpec {
	return []changeSpec{
		{"updates/check", "updates", false, false, func(*http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpUpdateCheck}, "system.update_check", nil
		}, false},
		{"updates/search", "updates", false, false, func(r *http.Request) (gatectl.Request, string, error) {
			return p.online(r, gatectl.OpUpdateSearch, "system.update_search")
		}, false},
		{"updates/fetch", "updates", false, false, func(r *http.Request) (gatectl.Request, string, error) {
			return p.online(r, gatectl.OpUpdateFetch, "system.update_fetch")
		}, false},
		{"updates/test", "updates", false, false, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpUpdateTest,
				Update: &gatectl.UpdateRequest{URL: p.source(r.Context()).URL}}, "system.update_test", nil
		}, false},
		{"updates/install", "updates", false, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpUpdateStart}, "system.update_install", nil
		}, false},
		{"updates/restore", "updates", false, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpUpdateRestore}, "system.update_restore", nil
		}, false},
		{"updates/discard", "updates", false, false, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpUpdateDiscard}, "system.update_discard", nil
		}, false},
		{wayAction, "updates", true, true, func(r *http.Request) (gatectl.Request, string, error) {
			proxy := &gatectl.UpdateProxy{Host: strings.TrimSpace(r.PostFormValue("proxy_host")),
				User: strings.TrimSpace(r.PostFormValue("proxy_user")), Password: r.PostFormValue("proxy_password")}
			proxy.HasPassword = proxy.Password == "" // keep the stored one
			if proxy.Host != "" {
				port, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("proxy_port")))
				if err != nil {
					return gatectl.Request{}, "", errInput
				}
				proxy.Port = port
			}
			s := &gatectl.Setting{Kind: gatectl.SettingSource, Mirror: strings.TrimSpace(r.PostFormValue("mirror")), Proxy: proxy}
			// Only what the form changes; both if it changes nothing, which
			// writes the files again.
			if mirror, way := changedPart(r.PostForm, "mirror"), changedPart(r.PostForm, "proxy_host"); mirror && !way {
				s.Proxy = nil
			} else if way && !mirror {
				s.Mirror = ""
			}
			return gatectl.Request{Op: gatectl.OpSetting, Setting: s}, "system.setting", nil
		}, true},
	}
}

// online builds a request that reaches the internet or the mirror; the
// administrator has to switch that on first.
func (p *page) online(r *http.Request, op, action string) (gatectl.Request, string, error) {
	src := p.source(r.Context())
	if !src.Online {
		return gatectl.Request{}, "", errors.New("online source switched off")
	}
	return gatectl.Request{Op: op, Update: &gatectl.UpdateRequest{Kind: r.PostFormValue("kind"),
		Product: p.env.Product, URL: src.URL}}, action, nil
}

// updateRoutes are the routes of the updates page besides its forms.
func (p *page) updateRoutes() []module.Route {
	return []module.Route{
		{Method: http.MethodPost, Path: "updates/upload", Right: store.RightSystem, MaxBody: gatectl.MaxImport,
			Handler: http.HandlerFunc(p.upload)},
		{Method: http.MethodGet, Path: "updates/state", Right: store.RightSettings, Handler: http.HandlerFunc(p.updateProgress)},
		{Method: http.MethodGet, Path: "updates/sbom", Right: store.RightSettings, Handler: http.HandlerFunc(p.bill)},
		{Method: http.MethodPost, Path: "updates/source", Right: store.RightSystem, Draft: true, Handler: http.HandlerFunc(p.saveSource)},
	}
}

// bill sends the bill of materials of the installed software.
func (p *page) bill(w http.ResponseWriter, r *http.Request) {
	response, err := p.client.Call(r.Context(), gatectl.Request{Op: gatectl.OpBill, Actor: webui.CurrentUser(r).Username})
	if err != nil {
		p.env.Logger.Error("system: bill of materials failed", "error", err)
		http.Error(w, gatectl.Localize(err, p.env.Pages.Translator(r).Language), http.StatusServiceUnavailable)
		return
	}
	p.audit(r, "system.sbom_download", "")
	w.Header().Set("Content-Type", "application/vnd.cyclonedx+json; version=1.6")
	w.Header().Set("Content-Disposition", `attachment; filename="sbom.cdx.json"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(response.Output)))
	w.Header().Set("Cache-Control", "no-store")
	if _, err = io.WriteString(w, response.Output); err != nil {
		p.env.Logger.Warn("system: download of the bill of materials interrupted", "error", err)
	}
}

// upload stores one file of an update in the import directory; the
// script sends each file as the body of its own request. The first file
// of an upload clears what an earlier, unfinished upload left.
func (p *page) upload(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !gatectl.ValidImport(name) {
		http.Error(w, "invalid file name", http.StatusBadRequest)
		return
	}
	// The state call lets gatectl create the import directory.
	if _, err := p.client.Call(r.Context(), gatectl.Request{Op: gatectl.OpUpdateState, Actor: webui.CurrentUser(r).Username}); err != nil {
		p.env.Logger.Error("system: import directory not available", "error", err)
		http.Error(w, gatectl.Localize(err, p.env.Pages.Translator(r).Language), http.StatusServiceUnavailable)
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(time.Hour))
	_ = rc.SetWriteDeadline(time.Now().Add(time.Hour))
	var used int64
	dir := p.imports()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if r.URL.Query().Get("first") == "1" || e.Name() == name {
			_ = os.Remove(filepath.Join(dir, e.Name()))
			continue
		}
		if info, err := e.Info(); err == nil {
			used += info.Size()
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, gatectl.MaxImport-used+1))
	if err == nil && n > gatectl.MaxImport-used {
		err = fmt.Errorf("upload exceeds %d bytes", gatectl.MaxImport)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
		p.env.Logger.Warn("system: upload failed", "file", name, "error", err)
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *page) imports() string {
	if p.importDir != "" {
		return p.importDir
	}
	return gatectl.ImportDir
}

// updateFingerprint changes whenever the page of a running update should
// be reloaded.
func updateFingerprint(st *gatectl.UpdateState) string {
	text := "-"
	if st == nil {
		return text
	}
	for _, run := range []*gatectl.UpdateRun{st.Job, st.Run} {
		if run != nil {
			text += "|" + run.State + "|" + run.Step.String() + "|" + run.Started.Format(time.RFC3339)
		}
	}
	return text
}

// updateProgress answers the poll of the page while an update runs.
func (p *page) updateProgress(w http.ResponseWriter, r *http.Request) {
	response, err := p.client.Call(r.Context(), gatectl.Request{Op: gatectl.OpUpdateState, Actor: webui.CurrentUser(r).Username})
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, updateFingerprint(response.Update))
}

// saveSource stores the online source; it is a setting of the draft.
func (p *page) saveSource(w http.ResponseWriter, r *http.Request) {
	online := r.PostFormValue("online") == "1"
	link, valid := gatectl.SourceURL(r.PostFormValue("url"))
	interval := r.PostFormValue("interval")
	v := view{}
	if !slices.Contains(intervals, interval) {
		v.ErrorKey = "flash.invalid_input"
	} else if !valid {
		v.ErrorKey = "system.update_url_invalid"
	} else if webui.Checking(r) {
		_ = webui.Checked(r, nil)
		return
	} else {
		value := map[bool]string{true: "1", false: "0"}[online]
		err := p.env.Store.InTx(r.Context(), func(q store.Queries) error {
			return errors.Join(q.SetMeta(r.Context(), metaOnline, value), q.SetMeta(r.Context(), metaURL, link),
				q.SetMeta(r.Context(), metaInterval, interval))
		})
		if err != nil {
			v.Error = err.Error()
		} else {
			p.audit(r, "system.update_source", fmt.Sprintf("online %t %s %s", online, interval, link))
			v.MessageKey = "system.update_source_saved"
		}
	}
	if webui.Replaying(r) {
		switch {
		case v.ErrorKey != "":
			webui.ReplayError(r, v.ErrorKey)
		case v.Error != "":
			webui.ReplayError(r, v.Error)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if webui.Checking(r) {
		w.WriteHeader(http.StatusBadRequest)
	}
	p.show(w, r, p.pageSpec("updates"), v)
}

// Run reads the state for changes waiting for a confirmation and searches for updates in the configured
// interval when the online source is switched on. The result is kept for the
// tile; available updates are recorded as system event for the daily
// notification.
func (p *page) Run(ctx context.Context) error {
	// A change may be waiting for its confirmation since before the start.
	if _, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpState, Actor: "system"}); err != nil {
		p.env.Logger.Warn("system: state not readable at the start", "error", err)
	}
	// Short steps instead of one timer for the whole interval: a changed
	// setting applies soon, and a restart does not begin the interval again.
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			if p.searchDue(ctx, now) {
				p.checkLatest(ctx)
			}
		}
	}
}

// searchDue reports whether the regular search has to run. A failed one is
// repeated after a day at the latest, also with a longer interval.
func (p *page) searchDue(ctx context.Context, now time.Time) bool {
	src := p.source(ctx)
	if !src.Online || src.Interval == intervalOff {
		return false
	}
	db := p.env.Store
	text, err := db.Q().GetMeta(ctx, metaTried)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			p.env.Logger.Error("system: time of the last search not readable, no search", "error", err)
			return false
		}
		return true
	}
	tried, err := time.Parse(time.RFC3339, text)
	if err != nil || tried.After(now) { // the clock was set back
		return true
	}
	next := nextSearch(src.Interval, tried)
	if l := p.latest(ctx); l == nil || l.Failed() || l.Checked.Before(tried) {
		if day := tried.Add(24 * time.Hour); day.Before(next) {
			next = day
		}
	}
	return !now.Before(next)
}

func (p *page) checkLatest(ctx context.Context) {
	src := p.source(ctx)
	if !src.Online {
		return
	}
	db := p.env.Store
	if err := db.Q().SetMeta(ctx, metaTried, time.Now().Format(time.RFC3339)); err != nil {
		p.env.Logger.Error("system: update search not recorded", "error", err)
		return // it would run again at every step
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	// The check asks syspatch, pkg_add and the release directory; it may
	// take longer than a request of the web interface.
	var client caller = p.client
	if c, ok := p.client.caller.(gatectl.Client); ok {
		c.Timeout = 20 * time.Minute
		client = c
	}
	response, err := client.Call(ctx, gatectl.Request{Op: gatectl.OpUpdateLatest, Actor: "system",
		Update: &gatectl.UpdateRequest{Product: p.env.Product, URL: src.URL}})
	if err != nil || response.Update == nil || response.Update.Latest == nil {
		p.env.Logger.Warn("system: regular search for updates failed", "error", err)
		return
	}
	latest := response.Update.Latest
	err = p.keepLatest(ctx, latest)
	if detail := latestDetail(latest); err == nil && detail != "" {
		err = db.Q().RecordSystemEvent(ctx, store.EventUpdate, detail, time.Now())
	}
	if err != nil {
		p.env.Logger.Error("system: update check not stored", "error", err)
	}
}

// keepLatest stores the result of a search for the tile and the regular
// search.
func (p *page) keepLatest(ctx context.Context, latest *gatectl.UpdateLatest) error {
	db := p.env.Store
	data, err := json.Marshal(latest)
	if err != nil {
		return err
	}
	if old, err := db.Q().GetMeta(ctx, metaLatest); err == nil && old == string(data) {
		return nil
	}
	return db.Q().SetMeta(ctx, metaLatest, string(data))
}

// latestDetail names the available updates, "" without any.
func latestDetail(l *gatectl.UpdateLatest) string {
	var parts []string
	if l.Newer {
		parts = append(parts, l.Product+" "+l.Version)
	}
	if l.Patches > 0 {
		parts = append(parts, fmt.Sprintf("syspatch %d", l.Patches))
	}
	if l.Packages > 0 {
		parts = append(parts, fmt.Sprintf("pkg_add %d", l.Packages))
	}
	return strings.Join(parts, ", ")
}

// latest reads the result of the last search.
func (p *page) latest(ctx context.Context) *gatectl.UpdateLatest {
	db := p.env.Store
	data, err := db.Q().GetMeta(ctx, metaLatest)
	if err != nil {
		return nil
	}
	var l gatectl.UpdateLatest
	if json.Unmarshal([]byte(data), &l) != nil {
		return nil
	}
	return &l
}

// updatesTile summarises the online source and the last search.
func (p *page) updatesTile(ctx context.Context) module.Tile {
	tile := module.Tile{Path: base + "updates", TitleKey: "system.updates"}
	if !p.source(ctx).Online {
		tile.Status, tile.StatusKey = "off", "system.update_tile_offline"
		return tile
	}
	l := p.latest(ctx)
	if l == nil {
		tile.Texts = append(tile.Texts, module.Text{Key: "system.update_tile_unchecked"})
		return tile
	}
	if l.Newer {
		tile.Lines = append(tile.Lines, l.Product+" "+l.Version)
	}
	if l.Patches > 0 || l.Packages > 0 {
		tile.Texts = append(tile.Texts, module.Text{Key: "system.update_tile_os", Args: []any{l.Patches, l.Packages}})
	}
	tile.Texts = append(tile.Texts, module.Text{Key: "system.update_tile_checked", Args: []any{l.Checked.Local().Format("2006-01-02 15:04")}})
	switch {
	case latestDetail(l) != "":
		tile.Status, tile.StatusKey = "warn", "system.update_tile_available"
	case l.Failed():
		tile.Status, tile.StatusKey = "warn", "system.update_tile_failed"
	default:
		tile.Status, tile.StatusKey = "ok", "system.update_tile_current"
	}
	return tile
}

// updateRow is the state of one kind of updates after the last search.
type updateRow struct {
	Kind      string
	Installed gatectl.Text
	State     string // class of the badge
	Key       string // text of the badge
	Arg       any
	Detail    gatectl.Text
}

// updateRows returns the state of the product, the system patches and the
// packages, also before the first search.
func updateRows(l *gatectl.UpdateLatest) []updateRow {
	if l == nil {
		l = &gatectl.UpdateLatest{}
	}
	row := func(kind string, available any) updateRow {
		r := updateRow{Kind: kind, Key: "system.update_tile_unchecked"}
		area := l.Area(kind)
		if area != nil {
			r.Installed = area.Installed
		}
		switch {
		case available != nil:
			r.State, r.Key, r.Arg = "warn", "system.update_available", available
		case area == nil:
		case !area.Error.IsZero():
			r.State, r.Key, r.Detail = "warn", "system.update_tile_failed", area.Error
		case !area.Note.IsZero():
			r.Key, r.Detail = "system.update_no_release", area.Note
		default:
			r.State, r.Key = "ok", "system.update_tile_current"
		}
		return r
	}
	count := func(n int) any {
		if n == 0 {
			return nil
		}
		return strconv.Itoa(n)
	}
	var version any
	if l.Newer {
		version = l.Version
	}
	return []updateRow{row(gatectl.UpdateProduct, version), row(gatectl.UpdateSystem, count(l.Patches)), row(gatectl.UpdatePackages, count(l.Packages))}
}

// updateList is what the table of updates shows.
type updateList struct {
	L     i18n.Translator
	Items []gatectl.UpdateItem
}

// Classified reports whether an item names a class of the errata page.
func (l updateList) Classified() bool {
	return slices.ContainsFunc(l.Items, func(i gatectl.UpdateItem) bool { return i.Class != "" })
}

// ofKind returns the updates of one kind.
func ofKind(l *gatectl.UpdateLatest, kind string) []gatectl.UpdateItem {
	var items []gatectl.UpdateItem
	for _, i := range l.Items {
		if i.Kind == kind {
			items = append(items, i)
		}
	}
	return items
}

// fetchForm is the button that downloads the updates of one kind.
type fetchForm struct {
	Page any
	Kind string
	Busy bool
}
