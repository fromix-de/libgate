package system

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/pairstate"
)

// TestPassiveNode: the common settings are refused, those of the node and
// its operation are not.
func TestPassiveNode(t *testing.T) {
	now := time.Now()
	sitePair = &pairstate.Status{Node: "gate2", Partner: "gate1", Management: "192.0.2.11", Paired: true, Shared: []string{"198.51.100.1"},
		Contact: now.Add(-time.Hour), Synced: now.Add(-time.Hour), Updated: now, Result: string(pairstate.Same), Open: []string{"dns"}, Preferred: "gate2", Stay: true}
	t.Cleanup(func() { sitePair = nil })
	site, _ := newSite(t, newFakeGate())
	for path, refused := range map[string]bool{
		"time/zone": true, "time/syslog": true, "source": true, "clients": true, "updates/way": true,
		"accounts/grant": true, "accounts/revoke": true, "accounts/key-add": true, "accounts/key-delete": true, "accounts/remove": true,
		"net": false, "names/hostname": false, "confirm": false, "source-confirm": false, "maintenance/diagnose": false, "updates/check": false,
	} {
		if got := site.Post(base+path, url.Values{}).Code == http.StatusLocked; got != refused {
			t.Errorf("%s refused = %t", path, got)
		}
	}
	body := site.Get(pairPath).Body.String()
	for _, want := range []string{"gate1 (192.0.2.11)", "198.51.100.1", "<dd>Backup", "gate2, stays backup", "cannot be reached", "not transferred", "gatectl ha share"} {
		if !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
			t.Errorf("page of the pair misses %q", want)
		}
	}
}
