//go:build demo

// Package demo shows the web interface of a product with invented data for the
// screenshots of the manual (release/capture.mjs). It is built only with the
// tag "demo" and listens on 127.0.0.1. All addresses are from the ranges for
// documentation (RFC 5737). DEMO_LANG=en selects English, DEMO_FRESH=1 the
// state after the installation.
package demo

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/gatectl"
	_ "github.com/fromix-de/libgate/module/system" // the pages of gateOS
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/redact"
	"github.com/fromix-de/libgate/webui/webuitest"
)

// Text returns the text in the language of the demo.
func Text(de, en string) string {
	if os.Getenv("DEMO_LANG") == "en" {
		return en
	}
	return de
}

// Fresh reports whether the demo shows the state after the installation.
func Fresh() bool { return os.Getenv("DEMO_FRESH") != "" }

// Appliance is the invented gateOS below the demo of a product.
type Appliance struct {
	// Product is the program, Host the name of the first node and Partner that
	// of the second.
	Product, Host, Partner string
	// Port is the port in the access list of the product.
	Port string
	// Outbound are the connections of the product, Services its services,
	// Listeners its sockets beside the web interface.
	Outbound  []gatectl.OutboundService
	Services  []string
	Listeners []gatectl.Socket
	// Package is a package of the product with a correction.
	Package gatectl.UpdateItem
}

// Addresses of the demo: the shared one for the clients of the product and
// those of the first node.
const (
	shared     = "198.51.100.10"
	management = "192.0.2.11"
)

// Main runs the tests. When the system module calls the test program as doas,
// it answers for gatectl instead.
func (a Appliance) Main(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "-n" && os.Args[3] == "web" {
		var request gatectl.Request
		if json.NewDecoder(os.Stdin).Decode(&request) != nil || json.NewEncoder(os.Stdout).Encode(a.answer(request, time.Now())) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Modules returns the configuration of the system module that calls this test
// program for gatectl.
func (a Appliance) Modules(t *testing.T) map[string]config.ModuleConfig {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The module wants an absolute path without a drive letter.
	volume := filepath.VolumeName(self)
	if volume != "" {
		t.Chdir(volume + `\`)
	}
	module := config.ModuleConfig{Enabled: true}
	if err := module.Settings.Encode(map[string]string{"doas": filepath.ToSlash(self[len(volume):])}); err != nil {
		t.Fatal(err)
	}
	return map[string]config.ModuleConfig{"system": module}
}

// Pair returns the state of the invented pair.
func (a Appliance) Pair(now time.Time) *pairstate.Status {
	return &pairstate.Status{Node: a.Host, Partner: a.Partner, Management: "192.0.2.12", Paired: true, Active: true, Preferred: a.Host,
		Shared: []string{shared, "203.0.113.10"}, Since: now.Add(-461 * time.Hour), Contact: now, Synced: now, Updated: now.Add(24 * time.Hour), Result: string(pairstate.Same)}
}

// Serve answers on address with every request signed in as user.
func Serve(t *testing.T, b *webuitest.Browsers, address, user string) {
	t.Log("demo on http://" + address)
	t.Fatal(http.ListenAndServe(address, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.Authorize(r, user)
		b.Handler.ServeHTTP(w, r)
	})))
}

func (a Appliance) answer(r gatectl.Request, now time.Time) gatectl.Response {
	bundled := gatectl.Plain(Text("gehört zu aggr0", "belongs to aggr0"))
	switch r.Op {
	case gatectl.OpState:
		return gatectl.Response{State: &gatectl.State{Revision: "1",
			DNS: gatectl.DNS{Servers: []string{"203.0.113.53"}}, SystemDNS: gatectl.DNS{Servers: []string{"192.0.2.53"}},
			Access: gatectl.Access{Interface: "em0", Revision: "1", Sources: []string{"192.0.2.0/24"},
				Clients: []string{"198.51.100.0/24"}, ClientsAddress: shared, ClientsPort: a.Port},
			Interfaces: []gatectl.Interface{
				{Name: "em0", Mode: "static", Address: management + "/24", Live: []string{management + "/24"}, Roles: []string{"MGMT"}, Editable: true, MAC: "00:00:5e:00:53:01", Link: "active"},
				{Name: "em1", Rdomain: 1, Mode: "static", Address: "198.51.100.11/24", Live: []string{"198.51.100.11/24"}, Roles: []string{"INT"}, Editable: true, MAC: "00:00:5e:00:53:02", Link: "active", Shared: shared, SharedActive: true},
				{Name: "em2", Rdomain: 1, Mode: "static", Address: "203.0.113.11/24", Live: []string{"203.0.113.11/24"}, Roles: []string{"EXT"}, Editable: true, MAC: "00:00:5e:00:53:03", Link: "active", Shared: "203.0.113.10", SharedActive: true},
				{Name: "aggr0", Mode: "none", Ports: []string{"em3", "em4"}, PortsDown: []string{"em4"}, Editable: true, MAC: "00:00:5e:00:53:04", Link: "active"},
				{Name: "em3", Mode: "none", Bundle: "aggr0", MAC: "00:00:5e:00:53:04", Link: "active", Note: bundled},
				{Name: "em4", Mode: "none", Bundle: "aggr0", MAC: "00:00:5e:00:53:05", Note: bundled},
				{Name: "vlan30", Rdomain: 1, Mode: "static", Address: "198.18.30.11/24", Live: []string{"198.18.30.11/24"}, Parent: "aggr0", Editable: true, MAC: "00:00:5e:00:53:04", Link: "active"}},
			Gateways: []gatectl.Gateway{{Address: "192.0.2.1", File: "/etc/mygate"}, {Rdomain: 1, Address: "203.0.113.1", File: "/etc/hostname.em2"}},
			Routes:   []gatectl.Route{{Destination: "10.20.0.0/16", Gateway: "192.0.2.2", Interface: "em0"}},
			Outbound: gatectl.Outgoing{Services: append([]gatectl.OutboundService{
				{Name: "dns", Target: gatectl.Target{Hosts: []string{"192.0.2.53", "203.0.113.53"}, Ports: "53"}},
				{Name: "ntp", Target: gatectl.Target{Hosts: []string{"192.0.2.123"}, Ports: "123"}},
				{Name: "syslog", Target: gatectl.Target{Hosts: []string{"192.0.2.60"}, Ports: "6514"}}}, a.Outbound...)}}}
	case gatectl.OpSystem:
		services := []gatectl.Service{{Name: "cron", Running: true}, {Name: "ntpd", Running: true, Restart: true}, {Name: "smtpd", Running: true, Restart: true},
			{Name: "snmpd", Running: true, Restart: true}, {Name: "sshd", Running: true}, {Name: "syslogd", Running: true}, {Name: "unbound", Running: true, Restart: true}}
		for _, name := range a.Services {
			services = append(services, gatectl.Service{Name: name, Running: true, Restart: true})
		}
		slices.SortFunc(services, func(x, y gatectl.Service) int { return strings.Compare(x.Name, y.Name) })
		return gatectl.Response{System: &gatectl.SystemInfo{Hostname: a.Host, Domain: "example.org", Version: "OpenBSD 8.0", Time: now,
			Booted: now.Add(-19*24*time.Hour - 5*time.Hour), Load: "0.18 0.21 0.19",
			RAM:      &gatectl.Memory{Size: "2.0G", Active: "412M", Free: "1.1G", Cache: "390M", Capacity: "20%"},
			Disks:    []gatectl.Disk{{Mount: "/", Size: "986M", Used: "182M", Capacity: "19%"}, {Mount: "/usr", Size: "3.9G", Used: "1.6G", Capacity: "43%"}, {Mount: "/var", Size: "24.2G", Used: "3.1G", Capacity: "13%"}},
			Links:    []gatectl.Link{{Name: "em0", MTU: 1500, Addresses: []string{management + "/24"}}, {Name: "em1", MTU: 1500, Addresses: []string{"198.51.100.11/24"}}, {Name: "em2", MTU: 1500, Addresses: []string{"203.0.113.11/24"}}},
			Services: services,
			Filter:   &gatectl.Filter{Enabled: true, Rules: 41}, Switches: []string{"library_aslr"}, Zone: "Europe/Berlin",
			NTPServers: []string{"192.0.2.123"}, NTPTrust: gatectl.TrustNo, NTPStatus: "1/1 peers valid, clock synced, stratum 3",
			LogHost: "192.0.2.60", LogPort: 6514, LogProto: "tls", LogLink: &gatectl.LogLink{State: gatectl.LogConnected},
			SNMP: &gatectl.SNMP{Enabled: true, Sources: []string{"192.0.2.70"}, Port: gatectl.SNMPPort, User: "monitoring", Hash: "sha256", Contact: "it-betrieb@example.org", Location: "RZ 1"}}}
	case gatectl.OpUpdateState:
		return gatectl.Response{Update: &gatectl.UpdateState{Mirror: gatectl.DefaultMirror, Proxy: &gatectl.UpdateProxy{},
			Latest: &gatectl.UpdateLatest{Product: a.Product, Version: "1.0.0", Installed: "1.0.0", Patches: 1, Packages: 1, Release: "8.0", Checked: now.Add(-3 * time.Hour),
				Items: []gatectl.UpdateItem{
					{Kind: gatectl.UpdateSystem, Name: "003_example", Summary: "Example of a patch", Date: "2026-12-21", Class: gatectl.ClassSecurity}, a.Package},
				Areas: []gatectl.UpdateArea{{Kind: gatectl.UpdateProduct, Installed: gatectl.Plain("1.0.0")}, {Kind: gatectl.UpdateSystem, Installed: gatectl.Plain("002")}, {Kind: gatectl.UpdatePackages}}}}}
	case gatectl.OpInventory:
		return gatectl.Response{Inventory: &gatectl.Inventory{Platform: "1.0.0", Kernel: "OpenBSD 8.0 (GENERIC.MP)", Machine: "amd64", Processor: "Example CPU", Processors: "2", Memory: "2.0G",
			Boot: now.Add(-461 * time.Hour), SecureLevel: "1", Packages: []string{a.Package.Name + "-" + a.Package.From},
			Mounts: []gatectl.Mount{{Device: "/dev/sd0a", Path: "/", Type: "ffs"}, {Device: "/dev/sd0e", Path: "/var", Type: "ffs", Options: "nodev, nosuid"}},
			Users:  []gatectl.LocalUser{{Name: "admin", ID: "1000", Shell: "/bin/ksh", Groups: []string{"wheel"}, Password: true}},
			Listeners: append([]gatectl.Socket{{Protocol: "tcp", Address: management + ":22", User: "root", Program: "sshd"},
				{Protocol: "tcp", Address: management + ":8443", User: "_" + a.Product, Program: a.Product}}, a.Listeners...),
			Rules: "block drop log all\n", Files: []redact.File{redact.NewFile("/etc/doas.conf", "root:wheel", "0600", []byte("permit :wheel\n"))}}}
	default:
		return gatectl.Response{Message: gatectl.Plain("ok")}
	}
}
