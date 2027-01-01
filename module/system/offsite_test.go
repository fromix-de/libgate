package system

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui/webuitest"
)

// The passphrase reaches gatectl, but no page, draft or audit entry.
func TestOffsitePassphrase(t *testing.T) {
	fake := newFakeGate()
	site, _ := newSite(t, fake)
	const pass = "correct horse battery"
	set := map[string]string{"offsite_enabled": "1", "offsite_host": "backup.example.org", "offsite_user": "gate", "offsite_host_key": "ssh-ed25519 AAAA",
		"offsite_password": pass, "offsite_repeat_password": pass}
	site.Draft(t, webuitest.Change{Page: base + offsitePage, Action: base + offsiteAction, Set: set})
	shown := site.Get(base+offsitePage).Body.String() + site.Get("/settings/review").Body.String()
	site.Activate(t)
	if o := fake.offsite; !o.Enabled || o.Passphrase != pass || o.Host != "backup.example.org" || o.Port != 22 || o.Keep != 14 {
		t.Errorf("gatectl received %+v", o)
	}
	shown += site.Get(base+offsitePage).Body.String() + site.Get("/audit").Body.String()
	if strings.Contains(shown, pass) || !strings.Contains(shown, "new passphrase") {
		t.Error("the passphrase is shown or its change is not in the audit log")
	}
	site.Draft(t, webuitest.Change{Page: base + offsitePage, Action: base + offsiteAction, Set: map[string]string{"offsite_keep": "0"}})
	site.Activate(t)
	if o := fake.offsite; o.Keep != 0 || o.Passphrase != "" || o.User != "gate" {
		t.Errorf("second change sent %+v", o)
	}
}

func TestOffsitePassphraseRepeated(t *testing.T) {
	form := url.Values{"offsite_port": {"22"}, "offsite_hour": {"2"}, "offsite_keep": {"1"}, "offsite_password": {"correct horse battery"}, "offsite_repeat_password": {"correct horse"}}
	post := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return r
	}
	if _, _, err := offsiteRequest(post()); err != errPassphrase {
		t.Error(err)
	}
	form.Set("offsite_hour", "x")
	if _, _, err := offsiteRequest(post()); err == nil {
		t.Error("invalid hour accepted")
	}
}

func TestOffsiteState(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		o         *gatectl.Offsite
		status    string
		lines     int
		pageShows string
	}{
		"off":     {&gatectl.Offsite{Host: "b.example"}, "off", 0, "Test connection"},
		"new":     {&gatectl.Offsite{Enabled: true, Host: "b.example", HasPassphrase: true}, "", 1, "Back up now"},
		"stored":  {&gatectl.Offsite{Enabled: true, Host: "b.example", Last: &gatectl.OffsiteRun{State: gatectl.RunDone, Success: now, File: "gateos-a.gbk"}}, "ok", 2, "gateos-a.gbk"},
		"failed":  {&gatectl.Offsite{Enabled: true, Host: "b.example", Last: &gatectl.OffsiteRun{State: gatectl.RunFailed, Error: gatectl.Plain("no <route>")}}, "warn", 1, "no &lt;route&gt;"},
		"running": {&gatectl.Offsite{Enabled: true, Host: "b.example", Last: &gatectl.OffsiteRun{State: gatectl.RunRunning}}, "", 1, "running"},
	} {
		tile := offsiteTile(c.o)
		if tile.Status != c.status || len(tile.Lines) != c.lines {
			t.Errorf("%s: %+v", name, tile)
		}
		fake := newFakeGate()
		fake.info.Offsite = c.o
		site, _ := newSite(t, fake)
		if body := site.Get(base + offsitePage).Body.String(); !strings.Contains(body, c.pageShows) {
			t.Errorf("%s: %q is missing", name, c.pageShows)
		}
	}
	if offsiteTile(nil) != nil {
		t.Error("tile without support")
	}
}

// TestBackupRights: a full backup holds every secret, so the management of the
// system neither creates nor redirects one.
func TestBackupRights(t *testing.T) {
	p := &page{}
	want := map[string]store.Right{"offsite/set": store.RightAdmin, "offsite/test": store.RightAdmin, "offsite/send": store.RightAdmin,
		"maintenance/backup": store.RightAdmin, "backup/download": store.RightAdmin, "maintenance/backup-delete": store.RightSystem, "snmp/set": store.RightSystem}
	for _, route := range p.Routes() {
		if right, ok := want[route.Path]; ok {
			if route.Right != right {
				t.Errorf("%s asks for %b", route.Path, route.Right)
			}
			delete(want, route.Path)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing: %v", want)
	}
}
