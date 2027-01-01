package system

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/webui"
)

// The system settings are split into pages of the settings menu. Each page
// reads what it shows from gatectl: the network state, the system settings
// or, on the pages that need them, the slower status and service list.

// view is the data of the page templates.
type view struct {
	State      *gatectl.State
	Info       *gatectl.SystemInfo
	ErrorKey   string // translation key of a refusal
	Error      string // refusal or failure reported by gatectl
	MessageKey string // translation key of a result
	Message    string // result reported by gatectl
	Output     string // result of a network test or the update status
	OutputKey  string // translation key of the heading of Output
	Window     int    // confirmation window in seconds
	RequestLog *module.RequestLog
	// Updates page.
	Update      *gatectl.UpdateState
	Source      updateSource
	Default     updateSource // Source of a new installation
	Mirror      string       // mirror of a new installation
	Latest      *gatectl.UpdateLatest
	Fingerprint string
	ParentHost  string // parent proxy of the product, a suggestion for updates
	ParentPort  int
	Product     string
}

// pageSpec is one page of the system settings.
type pageSpec struct {
	path    string
	title   string
	group   string   // settings menu group
	rank    int      // order in the group
	state   bool     // reads the network state
	details []string // reads the system settings with these details
	update  bool     // reads the state of updates
	tmpl    *template.Template
}

// Paths of pages named in more than one place.
const (
	routingPage = "routing"
	timePage    = "time"
	logPage     = "syslog"
)

func (p *page) pages() []pageSpec {
	return []pageSpec{
		// Names, network cards and roles.
		{path: "", title: "system.network", group: webui.SettingsGroupNetwork, rank: 10, state: true, details: []string{""}, tmpl: networkTmpl},
		{path: routingPage, title: "system.routing", group: webui.SettingsGroupNetwork, rank: 20, state: true, tmpl: routingTmpl},
		{path: "access", title: "system.access", group: webui.SettingsGroupSecurity, rank: 20, state: true, details: []string{""}, tmpl: accessTmpl},
		{path: logPage, title: "system.log_target", group: webui.SettingsGroupNotifications, rank: 30, details: []string{gatectl.DetailLog}, tmpl: logTmpl},
		{path: "status", title: "system.status", group: webui.SettingsGroupOperation, rank: 10, details: []string{gatectl.DetailStatus, gatectl.DetailServices}, tmpl: statusTmpl},
		{path: "updates", title: "system.updates", group: webui.SettingsGroupOperation, rank: 20, update: true, tmpl: updatesTmpl},
		{path: timePage, title: "system.time", group: webui.SettingsGroupOperation, rank: 40, details: []string{""}, tmpl: timeTmpl},
		{path: snmpPage, title: "system.snmp", group: webui.SettingsGroupOperation, rank: 45, details: []string{""}, tmpl: snmpTmpl},
		{path: offsitePage, title: "system.offsite", group: webui.SettingsGroupOperation, rank: 65, details: []string{""}, tmpl: offsiteTmpl},
		{path: "maintenance", title: "system.maintenance", group: webui.SettingsGroupOperation, rank: 70, state: true, details: []string{""}, tmpl: maintenanceTmpl},
	}
}

func (p *page) pageSpec(path string) pageSpec {
	for _, pg := range p.pages() {
		if pg.path == path {
			return pg
		}
	}
	return p.pages()[0]
}

// changesPage stands for the page of the changes of the web interface.
const changesPage = "changes"

// changeSpec is one form of the system settings. Settings (draft) are
// saved in the draft and carried out on activation; the other changes are
// carried out at once, with reauth after asking for the password. Confirming
// an open change needs none: it only keeps what was activated with the
// password and proves that the system can still be reached.
type changeSpec struct {
	path   string
	page   string // page shown after the change, or changesPage
	draft  bool
	reauth bool
	build  func(*http.Request) (gatectl.Request, string, error)
	shared bool // changes both nodes of a pair
}

func (p *page) changes() []changeSpec {
	f := func(r *http.Request, name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	return append([]changeSpec{
		{netAction, "", true, true, netRequest, false},
		{"rollback", changesPage, false, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpRollback, Token: r.PostFormValue("token")}, "system.rollback", nil
		}, false},
		{"confirm", changesPage, false, false, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpConfirm, Token: r.PostFormValue("token")}, "system.confirm", nil
		}, false},
		{"names/hostname", "", true, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpSetting, Setting: &gatectl.Setting{Kind: gatectl.SettingHostname,
				Hostname: f(r, "hostname"), Domain: f(r, "domain")}}, "system.setting", nil
		}, false},
		{"time/zone", timePage, true, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpSetting, Setting: &gatectl.Setting{Kind: gatectl.SettingTime,
				Zone: f(r, "zone"), Servers: strings.Fields(strings.ReplaceAll(f(r, "servers"), ",", " ")),
				Trusted: f(r, "ntp_trusted") != ""}}, "system.setting", nil
		}, true},
		{logAction, logPage, true, true, func(r *http.Request) (gatectl.Request, string, error) {
			port := 0
			if host := f(r, "log_host"); host != "" {
				var err error
				if port, err = strconv.Atoi(f(r, "log_port")); err != nil {
					return gatectl.Request{}, "", err
				}
			}
			s := &gatectl.Setting{Kind: gatectl.SettingSyslog, LogHost: f(r, "log_host"), LogPort: port, LogProto: f(r, "log_proto")}
			if s.LogHost != "" && s.LogProto == "tls" {
				s.LogCA = f(r, "log_ca") // the field is hidden for the other protocols
			}
			return gatectl.Request{Op: gatectl.OpSetting, Setting: s}, "system.setting", nil
		}, true},
		{snmpAction, snmpPage, true, true, snmpRequest, true},
		{"source", "access", true, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpSource, Revision: r.PostFormValue("revision"),
				Source: &gatectl.Replacement{Old: r.PostFormValue("old"), New: f(r, "sources")}}, "system.source", nil
		}, true},
		{"clients", "access", true, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpClients, Revision: r.PostFormValue("revision"),
				Clients: &gatectl.Replacement{Old: r.PostFormValue("old"), New: f(r, "sources")}}, "system.clients", nil
		}, true},
		{"access/ssh", "access", true, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpSetting, Setting: &gatectl.Setting{Kind: gatectl.SettingSSH,
				SSH: &gatectl.SSH{KeyOnly: f(r, "ssh_key_only") != ""}}}, "system.setting", nil
		}, true},
		{"source-confirm", changesPage, false, false, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpSourceConfirm, Token: r.PostFormValue("token")}, "system.source_confirm", nil
		}, false},
		{"services/restart", "status", false, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpService, Service: f(r, "service")}, "system.service", nil
		}, false},
		{"services/power", "status", false, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpPower, Action: f(r, "action")}, "system.power", nil
		}, false},
		{"maintenance/backup", "maintenance", false, true, func(r *http.Request) (gatectl.Request, string, error) {
			pass := r.PostFormValue("passphrase")
			if pass != r.PostFormValue("passphrase_again") {
				return gatectl.Request{}, "", errPassphrase
			}
			return gatectl.Request{Op: gatectl.OpBackup, Passphrase: pass}, "system.backup", nil
		}, false},
		{"maintenance/backup-delete", "maintenance", false, true, func(r *http.Request) (gatectl.Request, string, error) {
			return gatectl.Request{Op: gatectl.OpBackupDelete, File: f(r, "file")}, "system.backup_delete", nil
		}, false},
		{"maintenance/diagnose", "maintenance", false, false, func(r *http.Request) (gatectl.Request, string, error) {
			rd, err := strconv.Atoi(f(r, "rdomain"))
			if err != nil {
				return gatectl.Request{}, "", err
			}
			return gatectl.Request{Op: gatectl.OpDiagnose, Diagnose: &gatectl.Diagnose{Tool: f(r, "tool"),
				Target: f(r, "target"), Rdomain: rd}}, "system.diagnose", nil
		}, false},
	}, append(offsiteChanges(), p.updateChanges()...)...)
}

// change carries out one form and shows its page with the result. A change
// replayed by the activation reports its outcome to the activation instead.
func (p *page) change(w http.ResponseWriter, r *http.Request, spec changeSpec) {
	var v view
	response, err := p.call(r, spec.build, spec.reauth)
	language := p.env.Pages.Translator(r).Language
	if webui.Checking(r) {
		if webui.Checked(r, err) == nil {
			return
		}
		w.WriteHeader(http.StatusBadRequest) // the page below names the reason
	} else if err == nil && spec.path == logAction {
		err = p.forwardRequests(r)
	}
	switch {
	case errors.Is(err, errInput):
		v.ErrorKey = "flash.invalid_input"
	case errors.Is(err, errPassphrase):
		v.ErrorKey = "system.passphrase_differs"
	case isReauthError(err):
		v.ErrorKey = webui.ReauthKey(err)
	case errors.Is(err, errStale):
		v.ErrorKey = "system.stale"
	case err != nil:
		v.Error, v.Output = gatectl.Localize(err, language), response.Output
	default:
		v.Message, v.Output, v.Update = response.Message.In(language), response.Output, response.Update
		if response.Op == gatectl.OpConfirm || response.Op == gatectl.OpSourceConfirm {
			v.Message, v.MessageKey = "", "system.confirmed"
		}
	}
	if v.Output != "" {
		v.OutputKey = map[string]string{gatectl.OpDiagnose: "system.diagnose"}[response.Op]
	}
	if webui.Replaying(r) {
		switch {
		case v.ErrorKey != "":
			webui.ReplayError(r, v.ErrorKey)
		case v.Error != "":
			webui.ReplayError(r, v.Error)
		case response.Pending != nil:
			webui.ReplayPending(r)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if spec.page == changesPage || response.Pending != nil {
		p.env.Pages.RenderChanges(w, r, module.Outcome{Message: v.Message, MessageKey: v.MessageKey, Error: v.Error, ErrorKey: v.ErrorKey})
		return
	}
	p.show(w, r, p.pageSpec(spec.page), v)
}

// systemInfo reads parts of the system state at the same time; each part
// contains the settings, the services come from their own part.
func (p *page) systemInfo(ctx context.Context, actor string, details []string) (*gatectl.SystemInfo, error) {
	infos, errs := make([]*gatectl.SystemInfo, len(details)), make([]error, len(details))
	var group sync.WaitGroup
	for i, detail := range details {
		group.Go(func() {
			response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpSystem, Actor: actor, Detail: detail})
			infos[i], errs[i] = response.System, err
		})
	}
	group.Wait()
	info := infos[0]
	if info == nil {
		return nil, errors.Join(errs...)
	}
	for i, part := range infos {
		if part == nil || i == 0 {
			continue
		}
		info.Services, info.Filter, info.Switches = part.Services, part.Filter, part.Switches
		for _, text := range part.Errors {
			if !slices.ContainsFunc(info.Errors, func(t gatectl.Text) bool { return t.String() == text.String() }) {
				info.Errors = append(info.Errors, text)
			}
		}
	}
	return info, errors.Join(errs...)
}

// show reads what the page needs and renders it.
func (p *page) show(w http.ResponseWriter, r *http.Request, pg pageSpec, v view) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	actor := webui.CurrentUser(r).Username
	failed := func(what string, err error) {
		if v.Error == "" && v.ErrorKey == "" {
			v.ErrorKey = "system.unavailable"
		}
		p.env.Logger.Error("system: reading "+what+" failed", "error", err)
	}
	if pg.state {
		if response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpState, Actor: actor}); err != nil {
			failed("the state", err)
		} else {
			v.State = response.State
		}
	}
	if len(pg.details) > 0 {
		info, err := p.systemInfo(ctx, actor, pg.details)
		if err != nil {
			failed("the system settings", err)
		}
		v.Info = info
	}
	if pg.update {
		if v.Update == nil {
			if response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpUpdateState, Actor: actor}); err != nil {
				failed("the updates", err)
			} else {
				v.Update = response.Update
			}
		}
		v.Source, v.Default, v.Mirror, v.Product = p.source(ctx), p.defaultSource(), gatectl.DefaultMirror, p.env.Product
		// gatectl knows the last search, also one started on this page, and
		// what was installed since.
		if v.Update != nil && v.Update.Latest != nil {
			if err := p.keepLatest(ctx, v.Update.Latest); err != nil {
				p.env.Logger.Error("system: update search not stored", "error", err)
			}
		}
		v.Latest = p.latest(ctx)
		if p.env.ParentProxy != nil {
			v.ParentHost, v.ParentPort = p.env.ParentProxy()
		}
		v.Fingerprint = updateFingerprint(v.Update)
	}
	v.RequestLog = p.env.RequestLog
	v.Window = int(gatectl.ConfirmWindow.Seconds())
	p.env.Pages.RenderPage(w, r, pg.title, pg.tmpl, v)
}

// download serves the backup file of the export directory.
func (p *page) download(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("file")
	if gatectl.BackupOf(name) == "" {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(filepath.Join(gatectl.ExportDir, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	p.audit(r, "system.backup_download", name)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(webui.LongAnswer(w), r, name, info.ModTime(), file)
}
