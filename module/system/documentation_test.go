package system

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/redact"
	"github.com/fromix-de/libgate/report"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/systemdoc"
)

// fakeInventory answers the reading requests of the documentation and
// refuses everything else.
type fakeInventory struct {
	broken string
	domain int // routing domain of the interface
	other  []string
}

func (f *fakeInventory) Call(_ context.Context, r gatectl.Request) (gatectl.Response, error) {
	if r.Op == f.broken {
		return gatectl.Response{}, errors.New("no answer")
	}
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	switch r.Op {
	case gatectl.OpInventory:
		return gatectl.Response{Inventory: &gatectl.Inventory{Platform: "1.2.3", Kernel: "OpenBSD 8.0", SecureLevel: "1", Boot: now, Rules: "block drop log all\npass out inet proto udp from any to <out_ntp> port = 123 user = 83 keep state label \"out.ntp\"", RuleTables: map[string][]string{"out_ntp": {"192.0.2.77"}}, RuleUsers: map[string]string{"83": "_ntp"},
			Patches: []string{"001_first"}, Mounts: []gatectl.Mount{{Device: "/dev/sd0a", Path: "/", Type: "ffs"}},
			Users:     []gatectl.LocalUser{{Name: "operator1", Keys: []gatectl.Key{{Type: "ssh-ed25519", Fingerprint: "SHA256:abc"}}}},
			Listeners: []gatectl.Socket{{Protocol: "tcp", Address: "*:22", User: "root", Program: "sshd"}},
			Files:     []redact.File{redact.NewFile("/etc/doas.conf", "root:wheel", "0600", []byte("permit nopass :wheel\n")), {Path: "/etc/x", Error: "denied"}},
		}}, nil
	case gatectl.OpState:
		return gatectl.Response{State: &gatectl.State{Interfaces: []gatectl.Interface{{Name: "em0", Mode: "static", Address: "192.0.2.5/24", Rdomain: f.domain, Roles: []string{"INT"}}}, DNS: gatectl.DNS{Error: gatectl.Plain("no resolver")},
			Gateways: []gatectl.Gateway{{Address: "192.0.2.1"}}, Access: gatectl.Access{Interface: "em0", Sources: []string{"192.0.2.0/24"}}}}, nil
	case gatectl.OpSystem:
		return gatectl.Response{System: &gatectl.SystemInfo{Hostname: "gate", Domain: "example.org", LogHost: "192.0.2.9", LogPort: 6514, LogProto: "tls", NTPTrust: gatectl.TrustYes, SNMP: &gatectl.SNMP{Enabled: true, Sources: []string{"192.0.2.88"}, Port: 161, User: "monitor", Hash: "sha256"},
			Services: []gatectl.Service{{Name: "sshd", Running: true}}, Filter: &gatectl.Filter{Enabled: true, Rules: 37}, Switches: []string{"library_aslr"}}}, nil
	case gatectl.OpUpdateState:
		return gatectl.Response{Update: &gatectl.UpdateState{Run: &gatectl.UpdateRun{State: "done", Summary: gatectl.Plain("patches"), Started: now}}}, nil
	}
	f.other = append(f.other, r.Op)
	return gatectl.Response{}, errors.New("unexpected request")
}

func TestDocumentation(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	translator := catalog.Translator("en")
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.Second, store.Schema{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	build := func(broken string) (systemdoc.Contribution, string) {
		client := &fakeInventory{broken: broken}
		c := (&page{client: &tracker{caller: client}, env: module.Env{Store: db}}).Documentation(httptest.NewRequest("POST", "/documentation", nil), translator)
		if len(client.other) > 0 {
			t.Errorf("the documentation sent %v", client.other)
		}
		var out bytes.Buffer
		if err := systemdoc.Render(&out, systemdoc.Document{ID: "DOK-1", Contributions: []systemdoc.Contribution{c}}, report.Meta{Location: time.UTC}, report.Palette{}, translator); err != nil {
			t.Fatal(err)
		}
		return c, out.String()
	}
	c, content := build("")
	if !c.Platform || len(c.Gaps) != 1 || !strings.Contains(c.Gaps[0], "/etc/x: denied") {
		t.Errorf("gaps = %q", c.Gaps)
	}
	for _, want := range []string{"(gateOS)", "Yes, a slow clock", "(1.2.3)", "(OpenBSD 8.0)", "(001_first)", "(em0)", `(Clients \(INT\))`, "(192.0.2.5/24)", "(block drop log all)", "(out.ntp)", "(_ntp)", "(123)", "(192.0.2.77)", "(operator1)", "(SHA256:abc)", "(*:22)",
		"192.0.2.9, Port 6514, TLS", "(192.0.2.88)", "monitor, HMAC-SHA-256, AES-128", "(gate.example.org)", "(permit nopass :wheel)", "(Matches the template)", "patches, completed", "(active, 37 rules loaded)", "(library_aslr)"} {
		if !strings.Contains(content, want) {
			t.Errorf("documentation misses %q", want)
		}
	}
	// The resolver of routing domain 1 is missing only where the domain exists.
	client := &fakeInventory{domain: 1}
	c = (&page{client: &tracker{caller: client}, env: module.Env{Store: db}}).Documentation(httptest.NewRequest("POST", "/documentation", nil), translator)
	if !strings.Contains(strings.Join(c.Gaps, "\n"), "no resolver") {
		t.Errorf("gaps with routing domain 1 = %q", c.Gaps)
	}
	// A failed request leaves a named gap, not a silent hole.
	for _, op := range []string{gatectl.OpInventory, gatectl.OpState, gatectl.OpSystem, gatectl.OpUpdateState} {
		if c, content := build(op); !c.Platform || !strings.Contains(strings.Join(c.Gaps, "\n"), "no answer") || !strings.Contains(content, "no answer") {
			t.Errorf("%s: gaps = %q", op, c.Gaps)
		}
	}
}
