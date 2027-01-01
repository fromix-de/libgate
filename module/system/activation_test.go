package system

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/activate"
	"github.com/fromix-de/libgate/backup"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/settings/settingstest"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
	"github.com/fromix-de/libgate/webui/webuitest"
)

const testPassword = "correct horse battery"

// fakeGate plays gatectl with a state of its own. Like gatectl it
// refuses a change of an old state and a change while another one waits for
// its confirmation.
// testCA returns a CA certificate as PEM.
func testCA(t *testing.T) string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Log CA"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
}

type fakeGate struct {
	net     []gatectl.NetChange // of the last network request
	state   gatectl.State
	info    gatectl.SystemInfo
	mirror  string
	proxy   gatectl.UpdateProxy
	offsite gatectl.Offsite // as received, with the passphrase
	snmp    gatectl.SNMP    // of the last setting, with its secrets
	changes int
	during  func() // called while a setting is changed
	refuse  error  // answer to a check
	checked []gatectl.Request
}

func newFakeGate() *fakeGate {
	return &fakeGate{mirror: "https://mirror.example/pub/OpenBSD",
		info: gatectl.SystemInfo{Hostname: "gate", Domain: "example.org", Zone: "UTC", NTPServers: []string{"192.0.2.123"}, NTPTrust: gatectl.TrustNo,
			LogHost: "192.0.2.200", LogPort: 514, LogProto: "udp", SNMP: &gatectl.SNMP{Port: gatectl.SNMPPort, Hash: "sha256"}, Offsite: &gatectl.Offsite{Port: gatectl.SSHPort, Hour: 2, Keep: 14, PublicKey: "ssh-ed25519 AAAATEST gate"}},
		state: gatectl.State{Revision: "net-0", DNS: gatectl.DNS{Servers: []string{"198.51.100.53"}},
			SystemDNS: gatectl.DNS{Servers: []string{"192.0.2.53"}},
			Access:    gatectl.Access{Interface: "vio0", Revision: "access-0", Sources: []string{"192.0.2.0/24"}, Clients: []string{"198.51.100.0/24"}, ClientsAddress: "vio1", ClientsPort: "3128"},
			Interfaces: []gatectl.Interface{
				{Name: "vio0", Mode: "static", Address: "192.0.2.1/24", Roles: []string{"MGMT"}, Editable: true},
				{Name: "vio1", Rdomain: 1, Mode: "static", Address: "198.51.100.1/24", Roles: []string{"INT", "EXT"}, Editable: true},
				{Name: "vio2", Mode: gatectl.ModeUnused, MAC: "00:00:5e:00:53:02", Editable: true}},
			Gateways: []gatectl.Gateway{{Rdomain: 0, Address: "192.0.2.254", File: "/etc/mygate"}, {Rdomain: 1, Address: "198.51.100.254", File: "/etc/hostname.vio1"}}}}
}

func (f *fakeGate) Call(_ context.Context, r gatectl.Request) (gatectl.Response, error) {
	f.changes++
	next := func(part string, current *string) error {
		if r.Revision != *current {
			return errors.New("state changed")
		}
		*current = fmt.Sprintf("%s-%d", part, f.changes)
		return nil
	}
	switch r.Op {
	case gatectl.OpState:
		s := f.state
		s.Interfaces, s.Routes = slices.Clone(s.Interfaces), slices.Clone(s.Routes)
		return gatectl.Response{State: &s}, nil
	case gatectl.OpSystem:
		s := f.info
		return gatectl.Response{System: &s}, nil
	case gatectl.OpCheck:
		f.checked = append(f.checked, r)
		return gatectl.Response{}, f.refuse
	case gatectl.OpUpdateState:
		return gatectl.Response{Update: &gatectl.UpdateState{Mirror: f.mirror, Proxy: &f.proxy}}, nil
	case gatectl.OpClients:
		if err := next("access", &f.state.Access.Revision); err != nil {
			return gatectl.Response{}, err
		}
		f.state.Access.Clients = strings.Fields(r.Clients.New)
	case gatectl.OpSource:
		if err := next("access", &f.state.Access.Revision); err != nil {
			return gatectl.Response{}, err
		}
		f.state.Access.Sources = strings.Fields(r.Source.New)
	case gatectl.OpSetting:
		// The packet filter follows the destinations: the state of the access changes.
		f.state.Access.Revision = fmt.Sprintf("access-%d", f.changes)
		if f.during != nil {
			f.during()
		}
		s := r.Setting
		switch s.Kind {
		case gatectl.SettingHostname:
			f.info.Hostname, f.info.Domain = s.Hostname, s.Domain
		case gatectl.SettingTime:
			f.info.Zone, f.info.NTPServers, f.info.NTPTrust = s.Zone, s.Servers, gatectl.TrustNo
			if s.Trusted {
				f.info.NTPTrust = gatectl.TrustYes
			}
		case gatectl.SettingSyslog:
			f.info.LogHost, f.info.LogPort, f.info.LogProto, f.info.LogCA = s.LogHost, s.LogPort, s.LogProto, s.LogCA
		case gatectl.SettingSNMP:
			f.snmp = *s.SNMP
			shown := *s.SNMP
			shown.AuthPassword, shown.EncPassword, shown.Community = "", "", ""
			f.info.SNMP = &shown
		case gatectl.SettingOffsite:
			f.offsite = *s.Offsite
			shown := *s.Offsite
			shown.HasPassphrase, shown.Passphrase = shown.Passphrase != "" || f.info.Offsite.HasPassphrase, ""
			f.info.Offsite = &shown
		case gatectl.SettingSource:
			if s.Mirror != "" {
				f.mirror = s.Mirror
			}
			if s.Proxy != nil {
				f.proxy = *s.Proxy
				f.proxy.HasPassword, f.proxy.Password = f.proxy.Password != "", ""
			}
		}
	case gatectl.OpConfirm:
		if f.state.Pending == nil {
			return gatectl.Response{}, errors.New("nothing to confirm")
		}
		f.state.Previous, f.state.PreviousToken, f.state.Pending = f.state.Pending.Summary, "last-token", nil
	case gatectl.OpSourceConfirm:
		f.state.Access.Pending = nil
	case gatectl.OpRollback:
		if open := f.state.Pending; open != nil && r.Token != open.Token || open == nil && r.Token != f.state.PreviousToken {
			return gatectl.Response{}, errors.New("this change is no longer the last one")
		}
		if f.state.Pending == nil {
			f.state.Pending = &gatectl.Pending{Token: "token", Deadline: time.Now().Add(time.Minute), Summary: gatectl.Plain("back")}
			return gatectl.Response{Message: gatectl.Plain("back"), Pending: f.state.Pending}, nil
		}
		f.state.Pending = nil
		return gatectl.Response{Message: gatectl.Plain("taken back")}, nil
	case gatectl.OpNet:
		return f.change(r.Net, func() error { return next("net", &f.state.Revision) })
	default:
		return gatectl.Response{}, errors.New("unexpected request " + r.Op)
	}
	return gatectl.Response{Message: gatectl.Plain("ok")}, nil
}

func (f *fakeGate) change(list []gatectl.NetChange, next func() error) (gatectl.Response, error) {
	if f.state.Pending != nil {
		return gatectl.Response{}, errors.New("another change waits for its confirmation")
	}
	if err := next(); err != nil {
		return gatectl.Response{}, err
	}
	f.net = list
	management, kinds := false, []string{}
	for _, c := range list {
		management = f.one(c) == 0 && c.Kind != gatectl.KindDNS || management
		kinds = append(kinds, c.Kind)
	}
	if management {
		f.state.Pending = &gatectl.Pending{Token: "token", Deadline: time.Now().Add(time.Minute), Summary: gatectl.Plain(strings.Join(kinds, ", "))}
	}
	return gatectl.Response{Message: gatectl.Plain("ok"), Pending: f.state.Pending}, nil
}

// one carries out one change and returns its routing domain.
func (f *fakeGate) one(c gatectl.NetChange) int {
	domain := c.Rdomain
	card := func() *gatectl.Interface {
		i := slices.IndexFunc(f.state.Interfaces, func(i gatectl.Interface) bool { return i.Name == c.Interface })
		return &f.state.Interfaces[i]
	}
	switch c.Kind {
	case gatectl.KindDNS:
		if c.Rdomain == 0 {
			f.state.SystemDNS.Servers = c.Servers
		} else {
			f.state.DNS.Servers = c.Servers
		}
	case gatectl.KindDomain:
		card().Rdomain = c.Rdomain
	case gatectl.KindRoles:
		for _, role := range c.Roles {
			for i := range f.state.Interfaces {
				f.state.Interfaces[i].Roles = slices.DeleteFunc(slices.Clone(f.state.Interfaces[i].Roles), func(r string) bool { return r == role })
			}
			card().Roles = append(card().Roles, role)
		}
	case gatectl.KindAddress:
		card().Mode, card().Address, domain = c.Mode, c.Address, card().Rdomain
	case gatectl.KindAdd:
		card().Mode, card().Address, card().Rdomain = c.Mode, c.Address, c.Rdomain
	case gatectl.KindRemove:
		domain = card().Rdomain
		card().Mode, card().Address, card().Rdomain = gatectl.ModeUnused, "", 0
	case gatectl.KindGateway:
		f.state.Gateways[c.Rdomain].Address = c.Gateway
	case gatectl.KindRouteAdd:
		f.state.Routes = append(f.state.Routes, gatectl.Route{Rdomain: c.Rdomain, Destination: c.Destination, Gateway: c.Gateway, Interface: "vio0"})
	case gatectl.KindRouteSet:
		if c.Destination == gatectl.DefaultRoute {
			f.state.Gateways[c.Rdomain].Address = c.Gateway
			break
		}
		i := slices.IndexFunc(f.state.Routes, func(r gatectl.Route) bool { return r.Destination == c.Destination })
		f.state.Routes[i].Gateway = c.Gateway
	case gatectl.KindRouteDelete:
		if c.Destination == gatectl.DefaultRoute {
			f.state.Gateways[c.Rdomain].Address = ""
			break
		}
		f.state.Routes = slices.DeleteFunc(f.state.Routes, func(r gatectl.Route) bool { return r.Destination == c.Destination })
	}
	return domain
}

// newSite builds the web interface with the system module on fake.
// draftStore is the database of the last site of buildSite.
var draftStore *store.Store

func newSite(t *testing.T, fake *fakeGate) (webuitest.Site, *webuitest.Browsers) {
	t.Helper()
	old := newClient
	newClient = func(settings) caller { return fake }
	t.Cleanup(func() { newClient = old })
	return buildSite(t)
}

// testRequestLog is a request log of the product with its own switch.
func testRequestLog() *module.RequestLog {
	on := false
	return &module.RequestLog{LabelKey: "system.log_target", HintKey: "system.log_hint", Forwarded: func() bool { return on },
		SetForwarded: func(_ context.Context, value bool) error { on = value; return nil }}
}

// sitePair is the pair the node of buildSite belongs to.
var sitePair *pairstate.Status

func buildSite(t *testing.T) (webuitest.Site, *webuitest.Browsers) {
	t.Helper()
	ctx, dir, logger := context.Background(), t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(ctx, filepath.Join(dir, "test.db"), time.Second, store.Schema{})
	must(t, err)
	draftStore = db
	t.Cleanup(func() { db.Close() })
	cfg := settingstest.Defaults()
	cfg.UI.DefaultLanguage, cfg.UI.Timezone = "en", "UTC"
	cfg.Auth.FailureDelay, cfg.Auth.BcryptCost = 0, 10
	cfg.SettingsFile = filepath.Join(dir, "settings.yaml")
	live, _, err := settingstest.Format.Load(cfg)
	must(t, err)
	hash, err := webui.HashPassword(testPassword, 10)
	must(t, err)
	_, err = db.Q().CreateUser(ctx, "admin", hash, store.RolesOf(store.RoleAdmin), time.Now())
	must(t, err)
	description := webui.Product{Info: product.Info{Name: "testGate", Service: "testgate"},
		Branding: webui.Branding{Logo: "logo.svg", Width: 200, Height: 40, Favicon: "favicon.svg", FaviconType: "image/svg+xml", ThemeCookie: "test_theme"},
		Files: fstest.MapFS{"templates/shared.html": {Data: []byte(`{{define "producttab"}}{{end}}`)},
			"static/theme.css": {Data: []byte(":root{}")}, "static/logo.svg": {Data: []byte("<svg/>")}},
		Navigation:   []webui.NavSection{{Items: []webui.NavItem{{Path: "/users", LabelKey: "nav.users", Right: store.RightSettings}}}},
		SettingsTabs: []string{webui.TabApprovals, webui.TabDisplay, webui.TabRetention, webui.TabWeb, webui.TabNotifications, webui.TabBackup, webui.TabFile},
		NotifyEvents: settingstest.Events}
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	must(t, err)
	auth, err := webui.NewAuthenticator(db, live, nil, logger)
	must(t, err)
	renderer, err := webui.NewRenderer(webui.RendererSettings{Product: description, Settings: live, Status: func() activate.Status { return activate.Status{} }}, catalog, logger)
	must(t, err)
	var server *webui.Server
	modules, err := module.Load(map[string]config.ModuleConfig{"system": {Enabled: true}}, module.Env{Product: "testgate", Logger: logger, Store: db,
		Pages: renderer, Reauthenticate: auth.Reauthenticate, RequestLog: testRequestLog(), Pair: func() *pairstate.Status { return sitePair },
		Audit: func(r *http.Request, action, details string) error {
			return server.Audit(r.Context(), db.Q(), r, action, details)
		}})
	must(t, err)
	server = webui.NewServer(webui.Deps{Product: description, Config: cfg.Base, Settings: live, Store: db, Catalog: catalog, Modules: modules,
		Backups:  &backup.Service{Info: description.Info, Store: db, Settings: live, Dir: dir, Logger: logger, Now: time.Now},
		Renderer: renderer, Auth: auth, Logger: logger, Pair: func() *pairstate.Status { return sitePair }})
	handler, err := server.Handler(webui.Extension{Routes: func(*http.ServeMux) {}})
	must(t, err)
	browsers := &webuitest.Browsers{Handler: handler, Password: testPassword}
	do := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		if form != nil {
			form.Set(webui.CSRFField, browsers.Token("admin"))
		}
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		browsers.Authorize(r, "admin")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	return webuitest.Site{Password: testPassword,
		Get:  func(path string) *httptest.ResponseRecorder { return do(http.MethodGet, path, nil) },
		Post: func(path string, form url.Values) *httptest.ResponseRecorder { return do(http.MethodPost, path, form) }}, browsers
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const netPage = "/modules/system/"

// TestEveryFormTakesEffect saves each form of the system pages in the
// draft, activates it and reads the page again.
func TestEveryFormTakesEffect(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	site.Applied(t, []webuitest.Change{
		{Page: "/settings?tab=display", Action: "/settings/display", Set: map[string]string{"product_footer": "Fußzeile", "page_size": "55"}},
		{Page: "/settings?tab=approvals", Action: "/settings/approvals", Set: map[string]string{"max_custom_ttl": "5000h", "dns_resolver": "192.0.2.53"}},
		{Page: "/settings?tab=retention", Action: "/settings/retention", Set: map[string]string{"log_days": "11"}},
		{Page: "/users", Action: "/settings/passwords", Set: map[string]string{"min_password_length": "14"}},
		{Page: "/documentation", Action: "/settings/documentation", Set: map[string]string{"operator": "Amt", "location": "Haus 1"}},
		{Page: "/settings?tab=notifications", Action: "/settings/notifications", Set: map[string]string{"enabled": "1", "recipients": "admin@example.org", "sender": "gate@example.org", "time": "05:15", "subject": "Lage"}},
		{Page: "/settings?tab=backup", Action: "/settings/backup/schedule", Set: map[string]string{"enabled": "1", "time": "04:30", "keep": "9"}},
		{Page: netPage, Action: "/modules/system/names/hostname", Set: map[string]string{"hostname": "neu", "domain": "example.net"}},
		{Page: netPage, Action: netPath, Match: map[string]string{"kind": formRoles}, Set: map[string]string{"dns_system": "192.0.2.54 192.0.2.55", "dns_services": "198.51.100.54"}},
		{Page: base + timePage, Action: "/modules/system/time/zone", Set: map[string]string{"zone": "Europe/Berlin", "servers": "192.0.2.124", "ntp_trusted": "1"}},
		{Page: base + logPage, Action: "/modules/system/time/syslog", Set: map[string]string{"log_host": "192.0.2.201", "log_port": "6514", "log_proto": "tls", "log_ca": testCA(t), "log_requests": "1"}},
		{Page: base + snmpPage, Action: base + snmpAction, Set: map[string]string{"snmp_enabled": "1", "snmp_sources": "192.0.2.10\n198.51.100.0/24", "snmp_user": "monitor",
			"snmp_hash": "sha512", "snmp_port": "1161", "snmp_v2c": "1", "snmp_arp": "1", "snmp_contact": "IT", "snmp_location": "Room 1"}},
		{Page: base + offsitePage, Action: base + offsiteAction, Set: map[string]string{"offsite_enabled": "1", "offsite_host": "backup.example.org", "offsite_port": "2222", "offsite_user": "gate",
			"offsite_directory": "/srv/gate", "offsite_host_key": "ssh-ed25519 AAAA", "offsite_hour": "4", "offsite_keep": "30"}},
		{Page: netPage, Action: netPath, Match: map[string]string{"kind": formCard, "interface": "vio1"}, Set: map[string]string{"address": "198.51.100.2/24"}},
		{Page: base + routingPage, Action: netPath, Match: map[string]string{"kind": "route-set", "rdomain": "1", "destination": gatectl.DefaultRoute}, Set: map[string]string{"gateway": "198.51.100.253"}},
		{Page: "/modules/system/access", Action: "/modules/system/clients", Set: map[string]string{"sources": "198.51.100.0/25"}},
		{Page: "/modules/system/updates", Action: "/modules/system/updates/source", Set: map[string]string{"online": "1", "interval": "weekly"}},
		{Page: "/modules/system/updates", Action: "/modules/system/updates/way", Set: map[string]string{"mirror": "https://mirror2.example/pub/OpenBSD",
			"proxy_host": "proxy.example.net", "proxy_port": "8080", "proxy_user": "svc"}},
	})
	// Without a log host the requests are not sent either.
	site.Draft(t, webuitest.Change{Page: base + logPage, Action: "/modules/system/time/syslog", Set: map[string]string{"log_host": ""}})
	site.Activate(t)
	if body := site.Get(base + logPage).Body.String(); strings.Contains(body, `name="log_requests" value="1" class="switch" checked`) {
		t.Error("requests still sent without a log host")
	}
	site.Draft(t, webuitest.Change{Page: "/modules/system/access", Action: "/modules/system/source", Set: map[string]string{"sources": "192.0.2.128/25"}})
	site.Activate(t)
	if got := fake.state.Access.Sources; !slices.Equal(got, []string{"192.0.2.128/25"}) {
		t.Errorf("management sources = %v", got)
	}
	// A second source is added, the first one removed again.
	for _, sources := range []string{"192.0.2.128/25\n203.0.113.7", "203.0.113.7"} {
		site.Draft(t, webuitest.Change{Page: "/modules/system/access", Action: "/modules/system/source", Set: map[string]string{"sources": sources}})
		site.Activate(t)
		if got := strings.Join(fake.state.Access.Sources, "\n"); got != sources {
			t.Errorf("management sources = %q, want %q", got, sources)
		}
	}
}

// TestRoutesOfTheDraft: new routes show in the review and on the network
// page before they are active and are activated together, with one
// confirmation.
func TestRoutesOfTheDraft(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	add := func(destination string) {
		site.Draft(t, webuitest.Change{Page: base + routingPage, Action: netPath, Match: map[string]string{"kind": "route-add", "destination": ""},
			Set: map[string]string{"rdomain": "0", "destination": destination, "gateway": "192.0.2.250"}})
	}
	add("10.1.0.0/16")
	add("10.2.0.0/16")
	for _, path := range []string{base + routingPage, "/settings/review"} {
		body := site.Get(path).Body.String()
		for _, text := range []string{"10.1.0.0/16", "10.2.0.0/16", "192.0.2.250"} {
			if !strings.Contains(body, text) {
				t.Errorf("%s does not show %s of the draft", path, text)
			}
		}
	}
	if site.Activate(t); len(fake.state.Routes) != 2 || fake.state.Pending == nil || len(fake.net) != 2 {
		t.Fatalf("activation: %+v", fake.state.Routes)
	}
	if r := site.Post("/modules/system/confirm", url.Values{"token": {"token"}}); r.Code != http.StatusOK || fake.state.Pending != nil {
		t.Fatalf("confirm: %d", r.Code)
	}

	site.Draft(t, webuitest.Change{Page: base + routingPage, Action: netPath, Match: map[string]string{"kind": "route-delete", "destination": "10.1.0.0/16"}})
	if body := site.Get(base + routingPage).Body.String(); !strings.Contains(body, "Will be removed") {
		t.Error("the routing page does not mark the route to be removed")
	}
	if site.Activate(t); len(fake.state.Routes) != 1 {
		t.Fatalf("route not removed: %+v", fake.state.Routes)
	}
}

// TestRouteTable: static and default routes stand in one table and are
// changed and removed in the same way.
func TestRouteTable(t *testing.T) {
	fake := newFakeGate()
	fake.state.Routes = []gatectl.Route{{Rdomain: 1, Destination: "10.3.0.0/16", Gateway: "198.51.100.250", Interface: "vio1"}}
	site, _ := newSite(t, fake)
	match := func(kind, destination string) map[string]string {
		return map[string]string{"kind": kind, "rdomain": "1", "destination": destination}
	}
	site.Draft(t, webuitest.Change{Page: base + routingPage, Action: netPath, Match: match("route-set", "10.3.0.0/16"), Set: map[string]string{"gateway": "198.51.100.251"}})
	if site.Activate(t); fake.state.Routes[0].Gateway != "198.51.100.251" {
		t.Fatalf("gateway of the route not changed: %+v", fake.state.Routes)
	}
	site.Draft(t, webuitest.Change{Page: base + routingPage, Action: netPath, Match: match("route-delete", gatectl.DefaultRoute)})
	if body := site.Get(base + routingPage).Body.String(); !strings.Contains(body, "Will be removed") {
		t.Error("the routing page does not mark the default route to be removed")
	}
	if site.Activate(t); fake.state.Gateways[1].Address != "" || len(fake.state.Routes) != 1 {
		t.Fatalf("default route not removed: %+v", fake.state)
	}
	if body := site.Get(base + routingPage).Body.String(); !strings.Contains(body, "Not entered yet") {
		t.Error("the missing default route does not show")
	}
}

// TestCardOfTheDraft sets up an unused card in the draft and takes it out
// of use again.
func TestCardOfTheDraft(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	site.Draft(t, webuitest.Change{Page: netPage, Action: netPath, Match: map[string]string{"kind": "add", "interface": "vio2"},
		Set: map[string]string{"rdomain": "1", "address": "203.0.113.1/24"}})
	if body := site.Get(netPage).Body.String(); !strings.Contains(body, ">203.0.113.1/24</span>") || !strings.Contains(body, "In the draft") {
		t.Error("the network page does not show the card of the draft")
	}
	if site.Activate(t); fake.state.Interfaces[2].Address != "203.0.113.1/24" || fake.state.Interfaces[2].Rdomain != 1 {
		t.Fatalf("card not set up: %+v", fake.state.Interfaces[2])
	}
	site.Draft(t, webuitest.Change{Page: netPage, Action: netPath, Match: map[string]string{"kind": "remove", "interface": "vio2"}})
	if site.Activate(t); fake.state.Interfaces[2].Mode != gatectl.ModeUnused {
		t.Fatalf("card not removed: %+v", fake.state.Interfaces[2])
	}
}

// TestChangesOfAllParts activates changes together of which one alters the
// revision another one was made from.
func TestChangesOfAllParts(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	access := "/modules/system/access"
	site.Draft(t, webuitest.Change{Page: access, Action: "/modules/system/source", Set: map[string]string{"sources": "192.0.2.128/25"}})
	site.Draft(t, webuitest.Change{Page: access, Action: "/modules/system/clients", Set: map[string]string{"sources": "198.51.100.0/25"}})
	site.Draft(t, webuitest.Change{Page: netPage, Action: netPath, Match: map[string]string{"kind": formRoles}, Set: map[string]string{"dns_system": "192.0.2.54"}})
	site.Activate(t)
	a := fake.state.Access
	if !slices.Equal(a.Sources, []string{"192.0.2.128/25"}) || !slices.Equal(a.Clients, []string{"198.51.100.0/25"}) || fake.state.SystemDNS.Servers[0] != "192.0.2.54" {
		t.Fatalf("not all changes activated: %+v %v", a, fake.state.SystemDNS.Servers)
	}

}

// TestActivationWithoutBrowser: a browser that is closed during the
// activation does not leave an active change in the draft.
func TestActivationWithoutBrowser(t *testing.T) {
	fake := newFakeGate()
	site, browsers := newSite(t, fake)
	site.Draft(t, webuitest.Change{Page: netPage, Action: "/modules/system/names/hostname", Set: map[string]string{"hostname": "gate2"}})
	form := site.Form(t, webuitest.Change{Page: "/settings/review", Action: "/settings/activate"})
	form.Set("password", testPassword)
	ctx, cancel := context.WithCancel(context.Background())
	fake.during = cancel
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/settings/activate", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	browsers.Authorize(r, "admin")
	browsers.Handler.ServeHTTP(httptest.NewRecorder(), r)
	if ctx.Err() == nil || fake.info.Hostname != "gate2" {
		t.Fatalf("not activated: %+v", fake.info)
	}
	if body := site.Get("/settings/review").Body.String(); strings.Contains(body, `action="/settings/activate"`) || !strings.Contains(body, "<td>Activation") {
		t.Error("the change is still in the draft or missing in the history")
	}
}

// TestSettingChangedOutside: a setting of the system changed at the console
// after the draft was saved is not overwritten; mirror and proxy of the
// updates count apart.
func TestSettingChangedOutside(t *testing.T) {
	change := func(page, action string, set map[string]string) webuitest.Change {
		return webuitest.Change{Page: "/modules/system/" + page, Action: "/modules/system/" + action, Set: set}
	}
	host := webuitest.Change{Page: netPage, Action: "/modules/system/names/hostname", Set: map[string]string{"hostname": "gate2"}}
	zone := webuitest.Change{Page: base + timePage, Action: "/modules/system/time/zone", Set: map[string]string{"zone": "Europe/Berlin"}}
	target := webuitest.Change{Page: base + logPage, Action: "/modules/system/time/syslog", Set: map[string]string{"log_port": "1514"}}
	mirror := change("updates", wayAction, map[string]string{"mirror": "https://mirror2.example/pub/OpenBSD"})
	for _, tt := range []struct {
		name    string
		change  webuitest.Change
		outside func(*fakeGate)
		stale   bool
	}{
		{"nothing", host, func(*fakeGate) {}, false},
		{"other setting", host, func(f *fakeGate) { f.info.Zone = "Europe/Paris" }, false},
		{"domain", host, func(f *fakeGate) { f.info.Domain = "example.net" }, true},
		{"time servers", zone, func(f *fakeGate) { f.info.NTPServers = []string{"192.0.2.124"} }, true},
		{"trust in the time servers", zone, func(f *fakeGate) { f.info.NTPTrust = gatectl.TrustYes }, true},
		{"log host", target, func(f *fakeGate) { f.info.LogHost = "192.0.2.201" }, true},
		{"proxy, only the mirror drafted", mirror, func(f *fakeGate) { f.proxy.Host, f.proxy.Port = "192.0.2.8", 3128 }, false},
		{"mirror", mirror, func(f *fakeGate) { f.mirror = "https://mirror3.example/pub/OpenBSD" }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeGate()
			site, _ := newSite(t, fake)
			site.Draft(t, tt.change)
			tt.outside(fake)
			proxy := fake.proxy
			if got := strings.Contains(site.Activate(t), "changed after the draft was saved"); got != tt.stale {
				t.Errorf("refused as outdated: %v, want %v", got, tt.stale)
			}
			if fake.proxy != proxy {
				t.Errorf("proxy overwritten: %+v", fake.proxy)
			}
		})
	}
}

// TestOnlyTheSameSettingIsStale: a change from outside refuses the drafted
// changes of the same setting, no others.
func TestOnlyTheSameSettingIsStale(t *testing.T) {
	const access = "/modules/system/access"
	route := webuitest.Change{Page: base + routingPage, Action: netPath, Match: map[string]string{"kind": "route-add", "destination": ""},
		Set: map[string]string{"destination": "10.1.0.0/16", "gateway": "192.0.2.250"}}
	address := webuitest.Change{Page: netPage, Action: netPath, Match: map[string]string{"kind": formCard, "interface": "vio1"},
		Set: map[string]string{"address": "198.51.100.2/24"}}
	gateway := webuitest.Change{Page: base + routingPage, Action: netPath, Match: map[string]string{"kind": "route-set", "rdomain": "1", "destination": gatectl.DefaultRoute},
		Set: map[string]string{"gateway": "198.51.100.253"}}
	resolver := webuitest.Change{Page: netPage, Action: netPath, Match: map[string]string{"kind": formRoles}, Set: map[string]string{"dns_services": "198.51.100.54"}}
	proxy := webuitest.Change{Page: access, Action: "/modules/system/clients", Set: map[string]string{"sources": "198.51.100.0/26"}}
	source := webuitest.Change{Page: access, Action: "/modules/system/source", Set: map[string]string{"sources": "192.0.2.128/25"}}
	for _, tt := range []struct {
		name    string
		change  webuitest.Change
		outside func(*gatectl.State)
		stale   bool
	}{
		{"route, files rewritten", route, func(s *gatectl.State) { s.Revision = "console" }, false},
		{"address, files rewritten", address, func(s *gatectl.State) { s.Revision = "console" }, false},
		{"proxy, filter rewritten", proxy, func(s *gatectl.State) { s.Access.Revision = "console" }, false},
		{"address changed", address, func(s *gatectl.State) { s.Interfaces[1].Address = "198.51.100.9/24" }, true},
		{"gateway changed", gateway, func(s *gatectl.State) { s.Gateways[1].Address = "198.51.100.9" }, true},
		{"resolver changed", resolver, func(s *gatectl.State) { s.DNS.Servers = []string{"198.51.100.55"} }, true},
		{"other resolver changed", resolver, func(s *gatectl.State) { s.SystemDNS.Servers = []string{"192.0.2.55"} }, false},
		{"proxy changed", proxy, func(s *gatectl.State) { s.Access.Clients = []string{"198.51.100.0/25"} }, true},
		{"source changed", source, func(s *gatectl.State) { s.Access.Sources = []string{"192.0.2.0/25"} }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeGate()
			site, _ := newSite(t, fake)
			site.Draft(t, tt.change)
			tt.outside(&fake.state)
			if got := strings.Contains(site.Activate(t), "changed after the draft was saved"); got != tt.stale {
				t.Errorf("refused as outdated: %v, want %v", got, tt.stale)
			}
			if left := strings.Contains(site.Get("/settings/review").Body.String(), `action="/settings/activate"`); left != tt.stale {
				t.Errorf("still in the draft: %v, want %v", left, tt.stale)
			}
		})
	}
}

// TestDialogConfirmsWithEnter: Enter presses the first submit button, so
// the password dialog may have only the one that confirms.
func TestDialogConfirmsWithEnter(t *testing.T) {
	site, _ := newSite(t, newFakeGate())
	_, dialog, found := strings.Cut(site.Get("/settings/review").Body.String(), `id="reauth-dialog"`)
	if !found {
		t.Fatal("dialog missing")
	}
	dialog, _, _ = strings.Cut(dialog, "</dialog>")
	for _, button := range strings.Split(dialog, "<button")[1:] {
		if strings.Contains(button, `type="button"`) {
			continue
		}
		if !strings.Contains(button, `value="ok"`) {
			t.Fatalf("Enter presses <button%s", button)
		}
	}
}

// TestRestOfTheDraftKeepsItsBase: settings activated together with a
// refused form do not make the refused one count as outdated.
func TestRestOfTheDraftKeepsItsBase(t *testing.T) {
	site, _ := newSite(t, newFakeGate())
	site.Draft(t, webuitest.Change{Page: "/settings?tab=display", Action: "/settings/display", Set: map[string]string{"page_size": "55"}})
	entries := []store.DraftEntry{{Path: "/settings/backup/schedule", Page: "/settings?tab=backup", Title: "Backup", Form: "time=02%3A00&keep=0", CreatedAt: time.Now()}}
	for _, entry := range entries { // no page would save this value
		if err := draftStore.Q().PutDraft(context.Background(), entry); err != nil {
			t.Fatal(err)
		}
	}
	first := site.Activate(t)
	if site.Form(t, webuitest.Change{Page: "/settings?tab=display", Action: "/settings/display"}).Get("page_size") != "55" {
		t.Fatal("valid form not activated")
	}
	r := site.Post("/settings/activate", url.Values{"password": {testPassword}})
	if r.Code != http.StatusOK {
		t.Fatalf("the rest counts as outdated: %d %s\n%s", r.Code, r.Header().Get("Location"), first)
	}
}

// TestChangesPage: an activated network change waits on the page of the
// changes, every other page points to it, and it ends up in the history.
func TestChangesPage(t *testing.T) {
	const review, confirm, rollback = "/settings/review", "/modules/system/confirm", "/modules/system/rollback"
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	expect := func(where, body string, wanted, unwanted []string) {
		t.Helper()
		for _, text := range wanted {
			if !strings.Contains(body, text) {
				t.Errorf("%s: %q missing", where, text)
			}
		}
		for _, text := range unwanted {
			if strings.Contains(body, text) {
				t.Errorf("%s: unexpected %q", where, text)
			}
		}
	}
	change := func() string {
		site.Draft(t, webuitest.Change{Page: base + routingPage, Action: netPath, Match: map[string]string{"kind": "route-add", "destination": ""},
			Set: map[string]string{"rdomain": "0", "destination": "10.1.0.0/16", "gateway": "192.0.2.250"}})
		return site.Activate(t)
	}
	bar, badge := "draft-bar waiting", `nav-badge act`
	expect("before", site.Get(review).Body.String(), nil, []string{bar, badge, confirm, rollback})
	expect("activation", change(), []string{`data-page="` + review + `"`, confirm, rollback, badge}, []string{bar})
	expect("network page", site.Get(netPage).Body.String(), []string{bar, badge}, []string{confirm, rollback})
	expect("overview", site.Get("/settings").Body.String(), []string{bar, badge}, nil)

	r := site.Post(confirm, url.Values{"token": {"token"}})
	expect("confirmed", r.Body.String(), []string{"Change confirmed", "Last network change", rollback, "<td>Confirmation</td>", "<div>" + gatectl.KindRouteAdd + "</div>", "<td>Activation</td>"}, []string{confirm, bar, badge})

	r = site.Post(confirm, url.Values{"token": {"token"}})
	expect("confirmed twice", r.Body.String(), []string{"Failed: nothing to confirm"}, []string{confirm})
	if site.Post(rollback, url.Values{"password": {"wrong"}}); fake.state.Pending != nil {
		t.Fatal("taken back without the password")
	}
	if form := site.Form(t, webuitest.Change{Page: review, Action: rollback}); form.Get("token") != "last-token" {
		t.Errorf("the form names the change %q", form.Get("token"))
	}
	r = site.Post(rollback, url.Values{"password": {testPassword}, "token": {"last-token"}})
	expect("taking back", r.Body.String(), []string{confirm, badge, "<td>Undone</td>"}, []string{"Last network change"})
	r = site.Post(rollback, url.Values{"password": {testPassword}, "token": {"token"}})
	if expect("taken back at once", r.Body.String(), []string{"taken back"}, []string{confirm, badge}); fake.state.Pending != nil {
		t.Fatal("open change not taken back")
	}

	// A deadline that passed no longer calls for a confirmation.
	fake.state.Pending = &gatectl.Pending{Token: "token", Deadline: time.Now().Add(-time.Second), Summary: gatectl.Plain("late")}
	site.Get(review)
	expect("after the deadline", site.Get("/settings").Body.String(), nil, []string{bar, badge})
}

// TestEveryAnswerHasTheSettingsFrame: the answer to a form, also a refusal,
// shows the page of the menu in the same layout as the page itself.
func TestEveryAnswerHasTheSettingsFrame(t *testing.T) {
	site, _ := newSite(t, newFakeGate())
	p := &page{}
	for _, c := range p.changes() {
		path := "/modules/system/" + c.path
		body := site.Post(path, url.Values{"password": {testPassword}, "token": {"token"}}).Body.String()
		want := "/modules/system/" + c.page
		if c.page == changesPage {
			want = "/settings/review"
		}
		if !strings.Contains(body, `<div class="settings-body" data-page="`+want+`"`) {
			t.Errorf("%s is not shown as %s of the settings", path, want)
		}
		if !strings.Contains(body, `<a href="`+want+`"`) || strings.Count(body, ` class="active" aria-current="page"`) != 1 {
			t.Errorf("%s: %s is not marked in the menu", path, want)
		}
	}
	for path, want := range map[string]string{"/settings/display": "/settings?tab=display", "/settings/passwords": "/users", "/settings/backup/schedule": "/settings?tab=backup",
		"/settings/activate": "/settings/review", "/users": "/users"} {
		r := site.Post(path, url.Values{"password": {testPassword}})
		if r.Code == http.StatusSeeOther {
			continue
		}
		if !strings.Contains(r.Body.String(), `<div class="settings-body" data-page="`+want+`"`) {
			t.Errorf("%s is not shown as %s of the settings", path, want)
		}
	}
}

// TestSeparationTogether sets up two cards, gives them INT and EXT and
// enters the default route of their routing domain: one draft, one request.
func TestSeparationTogether(t *testing.T) {
	fake := newFakeGate()
	fake.state.Interfaces[0].Roles = []string{"MGMT", "INT", "EXT"}
	fake.state.Interfaces[1] = gatectl.Interface{Name: "vio1", Mode: gatectl.ModeUnused, MAC: "00:00:5e:00:53:01", Editable: true}
	fake.state.Gateways, fake.state.DNS = fake.state.Gateways[:1], gatectl.DNS{}
	site, _ := newSite(t, fake)
	if page := site.Get(netPage).Body.String(); strings.Contains(page, "Not entered yet") || !strings.Contains(page, `<option value="vio1" disabled`) {
		t.Fatal("network page before the draft")
	}
	set := func(card, address string) {
		site.Draft(t, webuitest.Change{Page: netPage, Action: netPath, Match: map[string]string{"kind": "add", "interface": card}, Set: map[string]string{"address": address}})
	}
	set("vio1", "198.51.100.1/24")
	set("vio2", "203.0.113.1/24")
	if page := site.Get(netPage).Body.String(); !strings.Contains(page, "reach the service of the product at 198.51.100.1") {
		t.Error("the choice does not tell the new address of the service")
	}
	site.Draft(t, webuitest.Change{Page: netPage, Action: netPath, Match: map[string]string{"kind": formRoles}, Set: map[string]string{"int": "vio1", "ext": "vio2", "dns_services": "203.0.113.53"}})
	site.Draft(t, webuitest.Change{Page: base + routingPage, Action: netPath, Match: map[string]string{"kind": "route-add", "rdomain": "1", "destination": gatectl.DefaultRoute}, Set: map[string]string{"gateway": "203.0.113.254"}})
	site.Activate(t)
	want := []gatectl.NetChange{
		{Kind: gatectl.KindAdd, Interface: "vio1", Mode: "static", Address: "198.51.100.1/24", Rdomain: 1},
		{Kind: gatectl.KindAdd, Interface: "vio2", Mode: "static", Address: "203.0.113.1/24", Rdomain: 1},
		{Kind: gatectl.KindRoles, Interface: "vio1", Roles: []string{"INT"}},
		{Kind: gatectl.KindRoles, Interface: "vio2", Roles: []string{"EXT"}},
		{Kind: gatectl.KindDNS, Rdomain: 1, Servers: []string{"203.0.113.53"}},
		{Kind: gatectl.KindRouteAdd, Rdomain: 1, Destination: gatectl.DefaultRoute, Gateway: "203.0.113.254"}}
	if !reflect.DeepEqual(fake.net, want) {
		t.Errorf("request\n%+v, want\n%+v", fake.net, want)
	}
}

// TestNetCheck: a form with an incomplete value does not get into the draft.
func TestNetCheck(t *testing.T) {
	site, _ := newSite(t, newFakeGate())
	for _, c := range []struct {
		match, set map[string]string
		want       string
	}{
		{map[string]string{"kind": "add", "interface": "vio2"}, map[string]string{"address": "192.0.2.77"}, "err=invalid_host_address"},
		{map[string]string{"kind": formCard, "interface": "vio1"}, map[string]string{"address": "198.51.100.0/24"}, "err=invalid_host_address"},
		{map[string]string{"kind": "add", "interface": "vio2"}, map[string]string{"mode": "dhcp", "address": ""}, "ok=drafted"},
		{map[string]string{"kind": "route-set", "destination": gatectl.DefaultRoute, "rdomain": "1"}, map[string]string{"gateway": "198.51.100"}, "err=invalid_gateway"},
		{map[string]string{"kind": "route-set", "destination": gatectl.DefaultRoute, "rdomain": "1"}, map[string]string{"gateway": "fd00::1"}, "err=invalid_gateway"},
		{map[string]string{"kind": formCard, "interface": "vio1"}, map[string]string{"address6": "fd00::/64"}, "err=invalid_host_address6"},
		{map[string]string{"kind": formCard, "interface": "vio1"}, map[string]string{"address6": "fd00::7/64"}, "ok=drafted"},
		{map[string]string{"kind": "route-add"}, map[string]string{"destination": "10.9.0.0", "gateway": "198.51.100.9"}, "err=invalid_network"},
		{map[string]string{"kind": formRoles}, map[string]string{"dns_system": "192.0.2.54/24"}, "err=invalid_ip"},
	} {
		page := netPage
		if strings.HasPrefix(c.match["kind"], "route-") {
			page = base + routingPage
		}
		form := site.Form(t, webuitest.Change{Page: page, Action: netPath, Match: c.match})
		for name, value := range c.set {
			form.Set(name, value)
		}
		form.Set("_back", page)
		if location := site.Post(netPath, form).Header().Get("Location"); !strings.Contains(location, c.want) {
			t.Errorf("%v: %s, want %s", c.set, location, c.want)
		}
	}
	if page := site.Get(netPage + "?err=invalid_host_address").Body.String(); !strings.Contains(page, "prefix notation") {
		t.Error("refusal without a message")
	}
}

// TestSettingCheck: gatectl validates a system setting before it gets into the
// draft. A gatectl without this operation leaves it to the activation.
func TestSettingCheck(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	form := site.Form(t, webuitest.Change{Page: netPage, Action: "/modules/system/names/hostname"})
	form.Set("hostname", "not valid")
	fake.refuse = errors.New("invalid host name")
	r := site.Post("/modules/system/names/hostname", form)
	if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "invalid host name") {
		t.Fatalf("refused value: %d", r.Code)
	}
	if len(fake.checked) != 1 || fake.checked[0].Setting.Hostname != "not valid" || fake.info.Hostname != "gate" {
		t.Fatalf("check: %+v, host name %q", fake.checked, fake.info.Hostname)
	}
	fake.refuse = errors.New(`unknown operation "check"`)
	if r := site.Post("/modules/system/names/hostname", form); !strings.Contains(r.Header().Get("Location"), "ok=drafted") {
		t.Fatalf("older gatectl: %d %s", r.Code, r.Header().Get("Location"))
	}
}

// TestConfirmWithoutPassword: the password was asked on activation, so an
// open change is confirmed with one click. Taking it back still asks.
func TestConfirmWithoutPassword(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	fake.state.Pending = &gatectl.Pending{Token: "token", Deadline: time.Now().Add(time.Minute), Summary: gatectl.Plain("test")}
	form := func(action string) string {
		_, rest, ok := strings.Cut(site.Get("/settings/review").Body.String(), `action="/modules/system/`+action+`"`)
		if !ok {
			t.Fatalf("no form %s", action)
		}
		text, _, _ := strings.Cut(rest, "</form>")
		return text
	}
	if text := form("confirm"); strings.Contains(text, "password") || strings.Contains(text, "data-reauth") {
		t.Errorf("confirmation asks for the password: %s", text)
	}
	if !strings.Contains(form("rollback"), "data-reauth") {
		t.Error("rollback does not ask for the password")
	}
	site.Post("/modules/system/confirm", url.Values{"token": {"token"}})
	if fake.state.Pending != nil {
		t.Error("not confirmed")
	}
}
