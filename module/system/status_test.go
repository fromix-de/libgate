package system

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/webui"
	"github.com/fromix-de/libgate/webui/webuitest"
)

func renderStatus(t *testing.T, info *gatectl.SystemInfo) string {
	t.Helper()
	catalog, err := i18n.Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := statusTmpl.Execute(&out, webui.Page{L: catalog.Translator("de"), CSRF: "token", Data: view{Info: info}}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestStatusPage(t *testing.T) {
	now := time.Date(2026, 12, 23, 17, 25, 0, 0, time.UTC)
	info := &gatectl.SystemInfo{Hostname: "gate", Time: now, Booted: now.Add(-18*time.Hour - 49*time.Minute), Load: "0.02 0.03 0.00",
		NTPServers: []string{"192.0.2.1"}, NTPStatus: "1/1 peers valid, clock synced, stratum 2",
		RAM:      &gatectl.Memory{Size: "2.0 GiB", Active: "100.0 MiB", Free: "738.0 MiB", Cache: "305.0 MiB", Capacity: "5%"},
		Disks:    []gatectl.Disk{{Mount: "/var", Size: "19.1 GiB", Used: "17.0 GiB", Capacity: "91%"}},
		Links:    []gatectl.Link{{Name: "lo0", MTU: 32768}, {Name: "pflog0"}, {Name: "vio0", MTU: 1500, Addresses: []string{"192.0.2.10/24"}}},
		Filter:   &gatectl.Filter{Enabled: true, Rules: 42},
		Services: []gatectl.Service{{Name: "sshd", Running: true, Restart: true}, {Name: "unbound_1", Restart: true}, {Name: "local_daemon", Running: true}},
		Switches: []string{"check_quotas", "library_aslr"}}
	page := renderStatus(t, info)
	for _, want := range []string{"18 h 49 min", "2 von 3 laufen", `badge warn">2 von 3`, "aktiv, 42 Regeln geladen", "DNS-Auflösung", "check_quotas, library_aslr", `value="91"`, "91 %", "738.0 MiB frei", "192.0.2.10/24", ">synchron<"} {
		if !strings.Contains(page, want) {
			t.Errorf("without %q", want)
		}
	}
	for _, wrong := range []string{"system.task", "lo0", "pflog0", "data-draft"} {
		if strings.Contains(page, wrong) {
			t.Errorf("shows %q", wrong)
		}
	}
	// A stopped service stands before the running ones.
	if strings.Index(page, "unbound_1") > strings.Index(page, "sshd") {
		t.Error("stopped service not first")
	}
	restarts := map[string]bool{}
	for _, f := range webuitest.Forms(t, page) {
		if f.Action == "/modules/system/services/restart" {
			restarts[f.Values.Get("service")] = f.Values.Get("csrf_token") == "token"
		}
	}
	if len(restarts) != 2 || !restarts["sshd"] || !restarts["unbound_1"] {
		t.Errorf("restart forms %v", restarts)
	}
	info.Filter = &gatectl.Filter{}
	if page = renderStatus(t, info); !strings.Contains(page, `class="missing">ausgeschaltet`) {
		t.Error("inactive packet filter not marked")
	}
}

func TestUptime(t *testing.T) {
	now := time.Now()
	for d, want := range map[time.Duration]string{0: "0 h 0 min", 75 * time.Minute: "1 h 15 min", 76*time.Hour + 5*time.Minute: "3 d 4 h", -time.Hour: ""} {
		if got := uptime(&gatectl.SystemInfo{Time: now, Booted: now.Add(-d)}); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
	if got := uptime(&gatectl.SystemInfo{Time: now}); got != "" {
		t.Errorf("unknown boot: %q", got)
	}
}
