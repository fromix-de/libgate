// Package system adds the system settings of gateOS to the settings of a
// product: network, names and DNS, time and logging, management access,
// system accounts, status, services and maintenance. Settings are saved in
// the draft of the web interface and carried out when it is activated;
// immediate actions such as a restart ask for the password in a dialog.
// gatectl carries out every change; the service runs it through one fixed
// doas(1) rule (see libgate/gatectl). A change of the management network must be confirmed in time from a new
// connection, otherwise gateOS takes it back.
package system

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/sandbox"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
)

func init() { module.Register("system", func() module.Module { return &page{} }) }

type settings struct {
	Doas    string        `yaml:"doas"`
	Timeout time.Duration `yaml:"timeout"`
}

// caller sends a request to gatectl; gatectl.Client in operation.
type caller interface {
	Call(ctx context.Context, request gatectl.Request) (gatectl.Response, error)
}

// newClient connects to gatectl; replaced in tests.
var newClient = func(s settings) caller { return gatectl.Client{Doas: s.Doas, Timeout: s.Timeout} }

type page struct {
	client    *tracker
	doas      string
	env       module.Env
	log       logWatch
	importDir string // gatectl.ImportDir; another directory in tests
	mibDir    string // gatectl.MIBDir; another directory in tests
}

func (*page) Name() string { return "system" }

func (p *page) Init(env module.Env) error {
	s := settings{Doas: "/usr/bin/doas", Timeout: 3 * time.Minute}
	if err := env.DecodeSettings(&s); err != nil {
		return err
	}
	if !strings.HasPrefix(s.Doas, "/") || s.Timeout < 10*time.Second {
		return errors.New("system: doas must be an absolute path and timeout at least 10s")
	}
	if env.Reauthenticate == nil || env.Audit == nil {
		return errors.New("system: product provides no password check or audit log")
	}
	p.client, p.doas = &tracker{caller: newClient(s)}, s.Doas
	p.env = env
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p.bootstrap(ctx)
	// gatectl creates the import directory of updates for installations
	// made before it existed; the sandbox fixes the visible paths at start.
	if _, err := os.Stat(gatectl.ImportDir); errors.Is(err, fs.ErrNotExist) {
		if _, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpUpdateState, Actor: "system"}); err != nil {
			env.Logger.Warn("system: import directory of updates not created", "error", err)
		}
	}
	return nil
}

func (p *page) SandboxPaths() []sandbox.Path {
	return []sandbox.Path{{Path: p.doas, Permissions: "x"}, {Path: gatectl.ExportDir, Permissions: "r"},
		{Path: gatectl.ImportDir, Permissions: "rwc"}, {Path: gatectl.MIBDir, Permissions: "r"}}
}

// rightOf returns the right to change something below a path of the module.
// A full backup holds every key and password hash: who creates it with a
// passphrase of their own or chooses where it goes gets the rights of root.
func rightOf(path string) store.Right {
	if path == "maintenance/backup" || path == "backup/download" || strings.HasPrefix(path, offsitePage) {
		return store.RightAdmin
	}
	return store.RightSystem
}

func (p *page) Routes() []module.Route {
	var routes []module.Route
	for _, pg := range p.pages() {
		routes = append(routes, module.Route{Method: http.MethodGet, Path: pg.path, Right: store.RightSettings, EditRight: rightOf(pg.path),
			NavLabelKey: pg.title, SettingsGroup: pg.group, SettingsRank: pg.rank,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.show(w, r, pg, view{}) })})
	}
	routes = append(routes,
		module.Route{Method: http.MethodGet, Path: "accounts", Right: store.RightSettings, EditRight: store.RightAdmin, NavLabelKey: "system.accounts",
			SettingsGroup: webui.SettingsGroupUsers, SettingsRank: 20,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.renderAccounts(w, r, accountsView{}) })},
		module.Route{Method: http.MethodGet, Path: "backup/download", Right: rightOf("backup/download"), Handler: http.HandlerFunc(p.download)},
		module.Route{Method: http.MethodGet, Path: mibsPath, Right: store.RightSettings, Handler: http.HandlerFunc(p.mibs)},
		module.Route{Method: http.MethodPost, Path: "accounts/remove", Right: store.RightAdmin, Shared: true, Handler: http.HandlerFunc(p.removeOrphan)})
	if p.env.Pair != nil {
		routes = append(routes, module.Route{Method: http.MethodGet, Path: "pair", Right: store.RightSettings, EditRight: store.RightSystem, NavLabelKey: "pair.title",
			SettingsGroup: webui.SettingsGroupOperation, SettingsRank: 60, Handler: http.HandlerFunc(p.showPair)})
	}
	routes = append(routes, p.updateRoutes()...)
	for _, spec := range p.changes() {
		route := module.Route{Method: http.MethodPost, Path: spec.path, Right: rightOf(spec.path), Draft: spec.draft, Shared: spec.shared,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.change(w, r, spec) })}
		if spec.path == netAction {
			route.Together, route.Check = true, netCheck
		}
		routes = append(routes, route)
	}
	for _, route := range p.accountRoutes() {
		routes = append(routes, module.Route{Method: http.MethodPost, Path: route.path, Right: store.RightAdmin, Shared: true,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.accountChange(w, r, route) })})
	}
	return routes
}

var (
	errInput      = errors.New("invalid input")
	errPassphrase = errors.New("passphrases differ")
	errStale      = errors.New("setting changed since the draft was saved")
	errNoAccess   = errors.New("no system account")
)

// reauthError is a failed confirmation with the own password.
type reauthError struct{ error }

func (e reauthError) Unwrap() error { return e.error }

func isReauthError(err error) bool {
	_, ok := errors.AsType[reauthError](err)
	return ok
}

// result is the answer of gatectl with the operation that was asked.
type result struct {
	gatectl.Response
	Op string
}

// call builds the request, checks the password again when reauth is set,
// sends the request to gatectl and records changes and confirmations in the
// audit log. A
// request replayed by the activation of the draft passes the password
// check through Reauthenticate and is moved onto the current state first.
func (p *page) call(r *http.Request, build func(*http.Request) (gatectl.Request, string, error), reauth bool) (result, error) {
	request, action, err := build(r)
	if errors.Is(err, errPassphrase) {
		return result{}, err
	}
	if err != nil {
		return result{}, errInput
	}
	if webui.Checking(r) {
		return p.check(r, request)
	}
	if reauth {
		if err = p.env.Reauthenticate(r, r.PostFormValue("password")); err != nil {
			p.audit(r, action, "password check failed")
			return result{}, reauthError{err}
		}
	}
	if reauth && !webui.Replaying(r) {
		// A closed browser neither interrupts a change nor its audit entry.
		r = r.WithContext(context.WithoutCancel(r.Context()))
	}
	request.Actor = webui.CurrentUser(r).Username
	if host, _, e := net.SplitHostPort(r.RemoteAddr); e == nil {
		request.Remote = host
	}
	if webui.Replaying(r) {
		if err := p.rebase(r, &request); err != nil {
			p.audit(r, action, describe(request)+" · refused: "+err.Error())
			return result{Op: request.Op}, err
		}
	}
	details := describe(request)
	confirms := request.Op == gatectl.OpConfirm || request.Op == gatectl.OpSourceConfirm
	switch {
	case confirms:
		details = p.client.summary(request.Token)
	case request.Op == gatectl.OpRollback:
		details = "" // the answer names the change
	}
	response, err := p.client.Call(r.Context(), request)
	if request.Op == gatectl.OpRollback && err == nil {
		// The audit action already says that it was taken back.
		details = strings.TrimPrefix(response.Message.String(), "taken back: ")
	}
	if err != nil {
		details += module.AuditFailed + err.Error()
	}
	if request.Op == gatectl.OpSetting {
		p.forgetLog() // the overview checks the new log host
	}
	if reauth || confirms {
		p.audit(r, action, details)
	}
	return result{Response: response, Op: request.Op}, err
}

// check has gatectl validate a change that is about to be saved in the draft.
// It needs neither a password nor an audit entry, as nothing changes. A
// gatectl that does not know the operation checks on activation only.
func (p *page) check(r *http.Request, request gatectl.Request) (result, error) {
	request.Op, request.Actor = gatectl.OpCheck, webui.CurrentUser(r).Username
	response, err := p.client.Call(r.Context(), request)
	if err != nil && strings.HasPrefix(err.Error(), "unknown operation") {
		err = nil
	}
	return result{Response: response, Op: request.Op}, err
}

func describe(r gatectl.Request) string {
	switch {
	case r.Net != nil:
		var list []string
		for _, n := range r.Net {
			rdomain := fmt.Sprintf("rdomain %d", n.Rdomain)
			if n.Kind == gatectl.KindAddress || n.Kind == gatectl.KindAddress6 || n.Kind == gatectl.KindRoles {
				rdomain = "" // not part of these changes
			}
			list = append(list, strings.Join(strings.Fields(fmt.Sprintf("%s %s %s %s %s %s %s %s %s", n.Kind, n.Interface, n.Mode, n.Address,
				rdomain, n.Destination, n.Gateway, strings.Join(n.Roles, ","), strings.Join(n.Servers, ","))), " "))
		}
		return strings.Join(list, "; ")
	case r.Source != nil:
		return "source " + r.Source.Old + " -> " + r.Source.New
	case r.Clients != nil:
		return "clients " + r.Clients.Old + " -> " + r.Clients.New
	case r.Setting != nil:
		s := r.Setting
		text := fmt.Sprintf("%s %s %s %s %s %s:%d %s", s.Kind, s.Hostname, s.Domain, s.Zone, strings.Join(s.Servers, ","), s.LogHost, s.LogPort, s.LogProto)
		for _, c := range cert.Authorities(s.LogCA) {
			text += " CA " + c.Subject + " SHA-256 " + c.Fingerprint
		}
		if s.SNMP != nil {
			return describeSNMP(s.SNMP)
		}
		if s.Offsite != nil {
			return describeOffsite(s.Offsite)
		}
		if s.SSH != nil {
			return fmt.Sprintf("%s key only %t", s.Kind, s.SSH.KeyOnly)
		}
		if s.Kind == gatectl.SettingSource {
			text = s.Kind + " mirror " + s.Mirror
			if address := s.Proxy.Address(); address != "" {
				text += " proxy " + address + " " + s.Proxy.User
			}
		}
		return text
	case r.Update != nil:
		return strings.TrimSpace(r.Op + " " + r.Update.Kind)
	case r.Service != "":
		return r.Op + " " + r.Service
	case r.Action != "":
		return r.Op + " " + r.Action
	case r.File != "":
		return r.Op + " " + r.File
	}
	return r.Op
}
