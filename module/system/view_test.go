package system

import (
	"bytes"
	"html/template"
	"maps"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
	"github.com/fromix-de/libgate/webui/webuitest"
)

// TestTemplatesRender executes every page with a full state, so that an
// error of a template shows before an administrator opens the page.
func TestTemplatesRender(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	pending := &gatectl.Pending{Token: "t", Deadline: time.Now().Add(time.Minute), Summary: gatectl.Plain("Adresse vio0")}
	state := &gatectl.State{Revision: "r1",
		Interfaces: []gatectl.Interface{{Name: "vio0", Roles: []string{"MGMT"}, Mode: "static", Address: "192.0.2.10/24", Live: []string{"192.0.2.10/24"}, Editable: true},
			{Name: "vio1", Rdomain: 1, Mode: "dhcp", Note: gatectl.Plain("fest")}},
		Gateways: []gatectl.Gateway{{Rdomain: 0, Address: "192.0.2.1", File: "/etc/mygate"}},
		Routes:   []gatectl.Route{{Rdomain: 0, Destination: "10.0.0.0/24", Gateway: "192.0.2.1", Interface: "vio0"}},
		DNS:      gatectl.DNS{Servers: []string{"192.0.2.53"}},
		Previous: gatectl.Plain("Route"), Pending: pending,
		Access: gatectl.Access{Interface: "vio0", Sources: []string{"192.0.2.0/24"}, Revision: "a1", Pending: pending,
			Clients: []string{"10.0.0.0/24", "10.1.0.0/24"}, ClientsAddress: "(vio1)", ClientsPort: "3128"},
		Outbound: gatectl.Outgoing{Services: []gatectl.OutboundService{{Name: "dns", Hosts: []string{"192.0.2.54"}, Ports: "53"},
			{Name: "ntp", Any: true}, {Name: "product_dns", Ports: "53"}}}}
	info := &gatectl.SystemInfo{Hostname: "gate", Domain: "example.org", Time: time.Now(), Zone: "UTC", NTPServers: []string{"a", "b"},
		Disks: []gatectl.Disk{{Mount: "/"}}, Services: []gatectl.Service{{Name: "sshd", Running: true, Restart: true}}, Filter: &gatectl.Filter{Enabled: true}, Switches: []string{"library_aslr"},
		Backup: gatectl.Backup{State: "done", File: "gateos-gate-20261222-120000.gbk"}, LogHost: "log", LogPort: 514, LogProto: "tcp", SNMP: &gatectl.SNMP{Enabled: true, V2c: true, Port: 161, Hash: "sha256", Sources: []string{"192.0.2.10"}}}
	data := view{State: state, Info: info, Error: "e", Output: "o", OutputKey: "system.diagnose"}
	accounts := accountsView{Rows: []accountRow{{User: store.User{ID: 1, Username: "admin", Roles: store.RolesOf(store.RoleAdmin)}, Access: true,
		Keys: []keyRow{{ID: 1, PublicKey: "ssh-ed25519 AAAA", OnSystem: true}, {ID: 2, PublicKey: "ssh-ed25519 CCCC"}}, SystemKeys: []string{"ssh-ed25519 BBBB"}, Existing: true},
		{User: store.User{ID: 2, Username: "bob", Roles: store.RolesOf(store.RoleAdmin)}, Keys: []keyRow{{ID: 3, PublicKey: "ssh-ed25519 DDDD"}}},
		{User: store.User{ID: 3, Username: "carol", Roles: store.RolesOf(store.RoleAdmin)}, Access: true}}, Orphans: []string{"old"}, Unlinked: []string{"root2"}}
	pages := map[string]struct {
		tmpl *template.Template
		data any
	}{"accounts": {accountsTmpl, accounts}}
	for _, pg := range (&page{}).pages() {
		pages[pg.title] = struct {
			tmpl *template.Template
			data any
		}{pg.tmpl, data}
	}
	for name, pg := range pages {
		var out bytes.Buffer
		err := pg.tmpl.Execute(&out, webui.Page{L: catalog.Translator("de"), CSRF: "token", Data: pg.data, User: store.User{Username: "admin", Roles: store.RolesOf(store.RoleAdmin)}})
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(out.String(), "name=\"password\"") && !strings.Contains(out.String(), "<noscript>") {
			t.Errorf("%s: visible password field", name)
		}
		// Destinations of the packet filter, with every service translated.
		if name == "system.access" && (!strings.Contains(out.String(), "192.0.2.54") || !strings.Contains(out.String(), "Alle Adressen") || strings.Contains(out.String(), "system.outbound")) {
			t.Errorf("%s: outgoing destinations missing or not translated", name)
		}
		if (name == "system.time" || name == "system.log_target") && strings.Count(out.String(), "Als DNS-Name eingetragen") != 1 {
			t.Errorf("%s: hint for servers configured by name missing", name)
		}
	}
}

func TestPostedKeys(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader("key=ssh-ed25519+AAAA+a&key=ssh-ed25519++BBBB"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_ = r.ParseForm()
	keys, err := postedKeys(r)
	if err != nil || len(keys) != 2 || keys[1] != "ssh-ed25519 BBBB" {
		t.Fatal(keys, err)
	}
	empty := httptest.NewRequest("POST", "/", strings.NewReader("key=+"))
	empty.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_ = empty.ParseForm()
	if _, err := postedKeys(empty); err == nil {
		t.Fatal("blank key accepted")
	}
}

// TestInterfaces: a card without a file is offered for setup, only a card
// without a role changes its routing domain or can be removed.
func TestInterfaces(t *testing.T) {
	state := &gatectl.State{Gateways: []gatectl.Gateway{{Rdomain: 0}, {Rdomain: 1}}, Interfaces: []gatectl.Interface{
		{Name: "vio0", Mode: "static", Address: "192.0.2.1/24", Roles: []string{"MGMT"}, Editable: true},
		{Name: "vio1", Mode: "static", Address: "198.51.100.1/24", Rdomain: 1, Editable: true},
		{Name: "vio2", Mode: gatectl.ModeUnused, MAC: "00:00:5e:00:53:02", Editable: true},
		{Name: "carp0", Mode: "manual", Note: gatectl.Plain("fest")}}}
	page := renderNetwork(t, state)
	for text, n := range map[string]int{`value="add"`: 1, `name="_key" value="card vio2"`: 1, `name="_key" value="card vio1"`: 2, `name="_key" value="card vio0"`: 1,
		`value="remove"`: 1, "00:00:5e:00:53:02": 2, "fest": 1, `name="kind" value="card"`: 2} {
		if got := strings.Count(page, text); got != n {
			t.Errorf("%s: %d times, want %d", text, got, n)
		}
	}
	if form := webuitest.Forms(t, page); len(form) == 0 {
		t.Fatal("no forms")
	} else {
		for _, f := range form {
			if f.Values.Get("kind") == formCard && f.Values.Has("rdomain") != (f.Values.Get("interface") == "vio1") {
				t.Errorf("routing domain of %s", f.Values.Get("interface"))
			}
		}
	}
}

// TestLinks: link aggregations and VLANs are shown with what they are on, and
// only what nothing depends on can be removed.
func TestLinks(t *testing.T) {
	state := &gatectl.State{Interfaces: []gatectl.Interface{
		{Name: "aggr0", Mode: modeNone, Ports: []string{"em2", "em3"}, PortsDown: []string{"em3"}, MAC: "00:00:5e:00:53:02", Link: "active", Editable: true},
		{Name: "em0", Mode: "static", Address: "192.0.2.1/24", Roles: []string{"MGMT", "INT", "EXT"}, Editable: true},
		{Name: "em2", Mode: modeNone, Bundle: "aggr0", Note: gatectl.Plain("gehört zu aggr0")},
		{Name: "em3", Mode: modeNone, Bundle: "aggr0", Note: gatectl.Plain("gehört zu aggr0")},
		{Name: "vlan30", Mode: "static", Address: "198.51.100.1/24", Rdomain: 1, Parent: "aggr0", Editable: true},
		{Name: "em4", Mode: gatectl.ModeUnused, Editable: true}}}
	page := renderNetwork(t, state)
	for text, n := range map[string]int{`value="link"`: 1, `name="old_ports" value="em2 em3"`: 1, `value="remove"`: 1, "VLAN auf aggr0": 2, "Ohne Verbindung im Bündel: em3": 2} {
		if got := strings.Count(page, text); got != n {
			t.Errorf("%s: %d times, want %d", text, got, n)
		}
	}
	for _, f := range webuitest.Forms(t, page) {
		if f.Values.Get("kind") == gatectl.KindRemove && f.Values.Get("interface") != "vlan30" {
			t.Errorf("%s can be removed", f.Values.Get("interface"))
		}
	}
	link := url.Values{"kind": {formLink}, "type": {gatectl.KindBundle}, "aggr": {"aggr1"}, "ports": {"em4, em5"}, "vnetid": {""}, "parent": {"em4"}}
	vlan := url.Values{"kind": {formLink}, "type": {gatectl.KindVLAN}, "aggr": {"aggr1"}, "ports": {""}, "vnetid": {"40"}, "parent": {"aggr0"}}
	ports := url.Values{"kind": {gatectl.KindBundle}, "interface": {"aggr0"}, "old_ports": {"em2 em3"}, "ports": {"em2 em4"}}
	none := url.Values{"kind": {formCard}, "interface": {"vlan30"}, "old_mode": {"static"}, "old_address": {"198.51.100.1/24"}, "mode": {modeNone}, "address": {"198.51.100.1/24"}}
	for _, c := range []struct {
		form url.Values
		want gatectl.NetChange
	}{
		{link, gatectl.NetChange{Kind: gatectl.KindBundle, Interface: "aggr1", Ports: []string{"em4", "em5"}}},
		{vlan, gatectl.NetChange{Kind: gatectl.KindVLAN, Interface: "vlan40", Parent: "aggr0"}},
		{ports, gatectl.NetChange{Kind: gatectl.KindBundle, Interface: "aggr0", Ports: []string{"em2", "em4"}}},
		{none, gatectl.NetChange{Kind: gatectl.KindAddress, Interface: "vlan30", Mode: modeNone}},
	} {
		if got, err := netChanges(c.form); err != nil || !reflect.DeepEqual(got, []gatectl.NetChange{c.want}) {
			t.Errorf("%+v %v, want %+v", got, err, c.want)
		}
		if err := netCheck(c.form); err != nil || !netCurrent(state, c.form) {
			t.Errorf("%v refused: %v", c.form, err)
		}
	}
	for _, bad := range []url.Values{
		{"kind": {formLink}, "type": {gatectl.KindBundle}, "ports": {""}}, {"kind": {formLink}, "type": {gatectl.KindBundle}, "ports": {"em2;sh"}},
		{"kind": {formLink}, "type": {gatectl.KindVLAN}, "vnetid": {"4095"}}, {"kind": {formLink}, "type": {gatectl.KindVLAN}, "vnetid": {"007"}},
		{"kind": {formLink}, "type": {gatectl.KindVLAN}, "vnetid": {""}}, {"kind": {gatectl.KindBundle}, "ports": {" "}}} {
		if netCheck(bad) == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if ports.Set("old_ports", "em2"); netCurrent(state, ports) {
		t.Error("a link aggregation that changed meanwhile")
	}
}

// TestNetChanges: a form sends only what changes.
func TestNetChanges(t *testing.T) {
	card := url.Values{"kind": {formCard}, "interface": {"vio1"}, "old_mode": {"static"}, "old_address": {"192.0.2.1/24"}, "old_rdomain": {"1"}, "mode": {"static"}, "address": {"192.0.2.1/24"}, "rdomain": {"1"}}
	roles := url.Values{"kind": {formRoles}, "mgmt": {"vio0"}, "old_int": {"vio0"}, "old_ext": {"vio0"}, "int": {"vio0"}, "ext": {"vio0"},
		"old_dns_system": {"192.0.2.53"}, "dns_system": {"192.0.2.53"}, "old_dns_services": {""}, "dns_services": {"192.0.2.53"}}
	with := func(v url.Values, set ...string) url.Values {
		n := maps.Clone(v)
		for i := 0; i < len(set); i += 2 {
			n[set[i]] = []string{set[i+1]}
		}
		return n
	}
	for name, c := range map[string]struct {
		form url.Values
		want []gatectl.NetChange
	}{
		"nothing":        {card, nil},
		"domain only":    {with(card, "rdomain", "0"), []gatectl.NetChange{{Kind: gatectl.KindDomain, Interface: "vio1"}}},
		"IPv6 added":     {with(card, "address6", "fd00::1/64"), []gatectl.NetChange{{Kind: gatectl.KindAddress6, Interface: "vio1", Address: "fd00::1/64"}}},
		"IPv6 removed":   {with(card, "old_address6", "fd00::1/64", "address6", ""), []gatectl.NetChange{{Kind: gatectl.KindAddress6, Interface: "vio1"}}},
		"no address":     {with(card, "old_address6", "fd00::1/64", "address6", "fd00::1/64", "mode", modeNone), []gatectl.NetChange{{Kind: gatectl.KindAddress, Interface: "vio1", Mode: modeNone}}},
		"DHCP":           {with(card, "mode", "dhcp"), []gatectl.NetChange{{Kind: gatectl.KindAddress, Interface: "vio1", Mode: "dhcp"}}},
		"no role":        {roles, nil},
		"system servers": {with(roles, "dns_system", "192.0.2.53, 192.0.2.54"), []gatectl.NetChange{{Kind: gatectl.KindDNS, Servers: []string{"192.0.2.53", "192.0.2.54"}}}},
		"both leave": {with(roles, "int", "vio1", "ext", "vio1"), []gatectl.NetChange{{Kind: gatectl.KindRoles, Interface: "vio1", Roles: []string{"INT", "EXT"}},
			{Kind: gatectl.KindDNS, Rdomain: 1, Servers: []string{"192.0.2.53"}}}},
		"both return": {with(roles, "old_int", "vio1", "old_ext", "vio2", "old_dns_services", "192.0.2.53"), []gatectl.NetChange{{Kind: gatectl.KindRoles, Interface: "vio0", Roles: []string{"INT", "EXT"}}}},
	} {
		if got, err := netChanges(c.form); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v, want %+v", name, got, err, c.want)
		}
	}
	for _, form := range []url.Values{{"kind": {"roles; sh"}}, {"kind": {"add"}, "rdomain": {"999"}}} {
		if _, err := netChanges(form); err == nil {
			t.Errorf("%v accepted", form)
		}
	}
}

func renderNetwork(t *testing.T, state *gatectl.State) string {
	t.Helper()
	catalog, err := i18n.Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := networkTmpl.Execute(&out, webui.Page{L: catalog.Translator("de"), CSRF: "token", Data: view{State: state}}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// TestRdomainOneOnlyWhenPresent: without services in routing domain 1
// the network tests offer no routing domain, and the network page asks for no
// default route of it.
func TestRdomainOneOnlyWhenPresent(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	render := func(tmpl *template.Template, state *gatectl.State) string {
		var out bytes.Buffer
		data := view{State: state, Info: &gatectl.SystemInfo{Hostname: "gate", Domain: "example.org", Time: time.Now(), Zone: "UTC"}}
		if err := tmpl.Execute(&out, webui.Page{L: catalog.Translator("de"), CSRF: "token", Data: data}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	single := &gatectl.State{Interfaces: []gatectl.Interface{{Name: "vio0", Rdomain: 0}}, DNS: gatectl.DNS{Error: gatectl.Plain("kein unbound.1.conf")},
		SystemDNS: gatectl.DNS{Servers: []string{"192.0.2.54", "192.0.2.55"}}}
	split := &gatectl.State{Interfaces: []gatectl.Interface{{Name: "vio0"}, {Name: "vio1", Rdomain: 1, Roles: []string{"INT"}}}, DNS: gatectl.DNS{Servers: []string{"192.0.2.53"}}}
	if page := render(networkTmpl, single); strings.Contains(page, "1 · Proxy") || !strings.Contains(page, `value="192.0.2.54 192.0.2.55"`) || strings.Contains(page, "unbound.1.conf") ||
		!strings.Contains(page, `id="names"`) {
		t.Error("network page without routing domain 1")
	}
	// Servers of the services that cannot be read are never replaced by a
	// proposal; without separation the field proposes those of the system.
	cards := []gatectl.Interface{{Name: "vio0", Roles: []string{"MGMT"}, Mode: "static", Address: "192.0.2.1/24", Editable: true},
		{Name: "vio1", Rdomain: 1, Roles: []string{"INT", "EXT"}, Mode: "static", Address: "198.51.100.1/24", Editable: true}}
	unread := &gatectl.State{Interfaces: cards, DNS: gatectl.DNS{Error: gatectl.Plain("unbound_1 unklar")}, SystemDNS: gatectl.DNS{Servers: []string{"192.0.2.54"}}}
	if page := render(networkTmpl, unread); strings.Contains(page, `name="dns_services"`) || !strings.Contains(page, "unbound_1 unklar") {
		t.Error("servers proposed for services whose servers cannot be read")
	}
	together := &gatectl.State{Interfaces: []gatectl.Interface{{Name: "vio0", Roles: []string{"MGMT", "INT", "EXT"}, Mode: "static", Address: "192.0.2.1/24", Editable: true}, cards[1]}, SystemDNS: unread.SystemDNS}
	together.Interfaces[1].Roles = nil
	if page := render(networkTmpl, together); !strings.Contains(page, `name="dns_services"`) {
		t.Error("no servers proposed for a separation")
	}
	if page := render(maintenanceTmpl, single); strings.Contains(page, `<select id="rdomain"`) || !strings.Contains(page, `name="rdomain" value="0"`) {
		t.Error("network test offers a routing domain without routing domain 1")
	}
	if page := render(maintenanceTmpl, split); !strings.Contains(page, `<select id="rdomain"`) {
		t.Error("network test misses the routing domain")
	}
}
