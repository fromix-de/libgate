package system

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/webui/webuitest"
)

// The secrets reach gatectl, but neither the page nor the audit log.
func TestSNMPSecrets(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	const login, encryption, community = "login-secret-1", "crypt-secret-2", "community-0815"
	site.Draft(t, webuitest.Change{Page: base + snmpPage, Action: base + snmpAction, Set: map[string]string{"snmp_enabled": "1", "snmp_sources": "192.0.2.10",
		"snmp_user": "monitor", "snmp_auth_password": login, "snmp_enc_password": encryption, "snmp_v2c": "1", "community_password": community}})
	drafted := site.Get(base+snmpPage).Body.String() + site.Get("/settings/review").Body.String()
	site.Activate(t)
	if s := fake.snmp; !s.Enabled || s.AuthPassword != login || s.EncPassword != encryption || s.Community != community || s.Port != 161 || s.Hash != "sha256" {
		t.Errorf("gatectl received %+v", s)
	}
	shown := drafted + site.Get(base+snmpPage).Body.String() + site.Get("/audit").Body.String()
	for _, secret := range []string{login, encryption, community} {
		if strings.Contains(shown, secret) {
			t.Errorf("%s is shown", secret)
		}
	}
	if !strings.Contains(shown, "new login password") {
		t.Error("the audit log does not name the new password")
	}
	// Another change leaves the secrets to gatectl.
	site.Draft(t, webuitest.Change{Page: base + snmpPage, Action: base + snmpAction, Set: map[string]string{"snmp_location": "Room 2"}})
	site.Activate(t)
	if s := fake.snmp; s.Location != "Room 2" || s.User != "monitor" || !s.V2c || s.AuthPassword+s.EncPassword+s.Community != "" {
		t.Errorf("second change sent %+v", s)
	}
}

// The overview of the settings shows the monitoring also while it is off.
func TestSNMPTile(t *testing.T) {
	for name, c := range map[string]struct {
		snmp          *gatectl.SNMP
		status, lines string
	}{
		"off":     {&gatectl.SNMP{Sources: []string{"192.0.2.10"}, User: "monitor"}, "off", ""},
		"on":      {&gatectl.SNMP{Enabled: true, Sources: []string{"192.0.2.10", "198.51.100.0/24"}, User: "monitor", V2c: true}, "ok", "SNMPv3, SNMPv2c|192.0.2.10, 198.51.100.0/24"},
		"foreign": {&gatectl.SNMP{Enabled: true, Foreign: true}, "ok", "/etc/snmpd.conf"},
	} {
		if tile := snmpTile(c.snmp); tile.Status != c.status || strings.Join(tile.Lines, "|") != c.lines {
			t.Errorf("%s: %+v", name, tile)
		}
	}
	if snmpTile(nil) != nil {
		t.Error("tile without support")
	}
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	if body := site.Get("/settings").Body.String(); !strings.Contains(body, `<a class="tile tile-off" href="`+base+snmpPage+`">`) {
		t.Error("the overview does not show the monitoring")
	}
}

func TestSNMPUnknown(t *testing.T) {
	fake := newFakeGate()
	fake.info.SNMP = nil
	site, _ := newSite(t, fake)
	if body := site.Get(base + snmpPage).Body.String(); strings.Contains(body, "snmp_enabled") || !strings.Contains(body, "does not support SNMP") {
		t.Error("the form is offered without support")
	}
}

// The audit log names what is switched off.
func TestDescribeSNMPOff(t *testing.T) {
	text := describeSNMP(&gatectl.SNMP{Port: 161, Hash: "sha256", Sources: []string{"192.0.2.10"}})
	for _, want := range []string{"snmp off, ", "user none", "v2c off", "arp off"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing in %q", want, text)
		}
	}
}

func TestSNMPForeign(t *testing.T) {
	fake := newFakeGate()
	fake.info.SNMP = &gatectl.SNMP{Enabled: true, Foreign: true, Port: 161, Hash: "sha256"}
	site, _ := newSite(t, fake)
	if body := site.Get(base + snmpPage).Body.String(); strings.Contains(body, "snmp_port") || !strings.Contains(body, "was not written by gateOS") {
		t.Error("values of a file by somebody else are shown")
	}
}

// gatectl receives the revision of the state the change was made for.
func TestSNMPRevision(t *testing.T) {
	fake := newFakeGate()
	fake.info.SNMP.Revision = "r1"
	site, _ := newSite(t, fake)
	site.Draft(t, webuitest.Change{Page: base + snmpPage, Action: base + snmpAction, Set: map[string]string{"snmp_location": "Room 2"}})
	site.Activate(t)
	if fake.snmp.Location != "Room 2" || fake.snmp.Revision != "r1" {
		t.Errorf("sent %+v", fake.snmp)
	}
}

func TestMIBArchive(t *testing.T) {
	dir := t.TempDir()
	if _, err := mibArchive(dir); err == nil {
		t.Error("empty archive offered")
	}
	for name, text := range map[string]string{"A-MIB.txt": "A", "B-MIB.txt": "B", "other": "x"} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0600))
	}
	data, err := mibArchive(dir)
	must(t, err)
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	var got []string
	for _, f := range z.File {
		r, err := f.Open()
		must(t, err)
		text, err := io.ReadAll(r)
		must(t, err)
		got = append(got, f.Name+"="+string(text))
	}
	if strings.Join(got, " ") != "A-MIB.txt=A B-MIB.txt=B" {
		t.Errorf("archive holds %q", got)
	}
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	if r := site.Get(base + mibsPath); r.Code != http.StatusNotFound && r.Header().Get("Content-Type") != "application/zip" {
		t.Errorf("download: %d", r.Code)
	}
}
