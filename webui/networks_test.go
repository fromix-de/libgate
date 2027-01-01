package webui

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

// networksEnv is a product that approves networks; allowed is the access list
// of the packet filter.
func networksEnv(t *testing.T, oneGroup bool, allowed ...string) (*testEnv, []string) {
	t.Helper()
	env := newTestEnv(t)
	var err error
	env.handler, err = env.server.Handler(Extension{
		Routes: func(*http.ServeMux) {},
		Networks: &Networks{Change: env.server.Store.InTx, OneGroup: oneGroup, LogPath: "/log?client=",
			Seen: func(context.Context, time.Time) (map[string]int64, error) {
				return map[string]int64{"192.0.2.7": 12, "192.0.2.9": 3, "198.51.100.1": 5}, nil
			},
			Allowed: func(*http.Request) ([]string, string, bool) { return allowed, "/access", len(allowed) > 0 }},
	})
	if err != nil {
		t.Fatal(err)
	}
	var groups []string
	for _, name := range []string{"Alpha", "Beta"} {
		id, err := env.server.Store.Q().CreateGroup(context.Background(), name, "", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		groups = append(groups, string(rune('0'+id)))
	}
	return env, groups
}

func TestNetworkPages(t *testing.T) {
	env, groups := networksEnv(t, false, "192.0.2.0/25")
	form := url.Values{"network": {"192.0.2.0/24"}, "name": {"Office"}, "group": groups, "excluded": {"192.0.2.9\n192.0.2.9"}, "ttl": {"0"}}
	if response := env.do(t, http.MethodPost, "/networks", "viewer", form); response.Code != http.StatusForbidden {
		t.Errorf("viewer approves a network: %d", response.Code)
	}
	response := env.post(t, "/networks", form)
	location := response.Header().Get("Location")
	if !strings.HasPrefix(location, "/networks/1?") {
		t.Fatalf("approve: %d %s", response.Code, location)
	}
	networks, err := env.server.Store.Q().ListNetworks(context.Background())
	if err != nil || len(networks) != 1 || len(networks[0].GroupIDs) != 2 || len(networks[0].Excluded) != 1 || !networks[0].ActiveAt(time.Now()) {
		t.Fatalf("stored %+v, %v", networks, err)
	}
	for _, user := range []string{"admin", "viewer"} {
		page := env.do(t, http.MethodGet, "/networks/1", user, nil).Body.String()
		for _, want := range []string{"Office", "/log?client=192.0.2.7", "Alpha", "Beta", "excluded", "192.0.2.0/25"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: the page lacks %q", user, want)
			}
		}
		if strings.Contains(page, "198.51.100.1") {
			t.Errorf("%s: the page shows an address of another network", user)
		}
		if strings.Contains(page, `action="/networks/1`) != (user == "admin") {
			t.Errorf("%s: wrong forms", user)
		}
		if list := env.do(t, http.MethodGet, "/networks", user, nil).Body.String(); !strings.Contains(list, "Office") {
			t.Errorf("%s: the list lacks the network", user)
		}
	}
	for _, step := range []struct {
		path string
		form url.Values
	}{
		{"/networks/1", url.Values{"name": {""}, "group": groups[:1], "excluded": {""}}},
		{"/networks/1/expiry", url.Values{"ttl": {"custom"}, "custom_amount": {"1"}, "custom_unit": {"h"}}},
	} {
		if response := env.post(t, step.path, step.form); !strings.Contains(response.Header().Get("Location"), "=saved") {
			t.Errorf("%s: %d %s", step.path, response.Code, response.Header().Get("Location"))
		}
	}
	network, err := env.server.Store.Q().NetworkByID(context.Background(), 1)
	if err != nil || network.Name != "" || len(network.GroupIDs) != 1 || len(network.Excluded) != 0 || network.Permanent() {
		t.Errorf("changed network %+v, %v", network, err)
	}
	if response := env.post(t, "/networks/1/delete", url.Values{}); !strings.HasPrefix(response.Header().Get("Location"), "/networks?") {
		t.Errorf("delete: %s", response.Header().Get("Location"))
	}
	entries, err := env.server.Store.Q().ListAudit(context.Background(), store.AuditFilter{}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, entry := range entries {
		if entry.Action != actionSignIn {
			actions = append(actions, entry.Action)
		}
	}
	if got := strings.Join(actions, " "); got != "network.delete network.expiry network.update network.approve" {
		t.Errorf("audit %q", got)
	}
}

func TestIPv6NetworkPage(t *testing.T) {
	for prefix, want := range map[string]string{"192.0.2.0/24": "256", "10.0.0.0/16": "65536", "fd00::/64": "2^64", "fd00::/127": "2"} {
		if got := (networkView{Network: store.Network{Prefix: netip.MustParsePrefix(prefix)}}).Size(); got != want {
			t.Errorf("%s: %s addresses, want %s", prefix, got, want)
		}
	}
}

func TestNetworkFormRefuses(t *testing.T) {
	env, groups := networksEnv(t, true)
	valid := func() url.Values {
		return url.Values{"network": {"192.0.2.0/24"}, "group": groups[:1], "ttl": {"0"}}
	}
	for name, change := range map[string]struct {
		field  string
		values []string
		key    string
	}{
		"host bits":            {"network", []string{"192.0.2.5/24"}, "invalid_host_network"},
		"too large":            {"network", []string{"10.0.0.0/8"}, "invalid_host_network"},
		"single address":       {"network", []string{"192.0.2.5/32"}, "invalid_host_network"},
		"IPv6":                 {"network", []string{"2001:db8::1/64"}, "invalid_host_network"},
		"large IPv6":           {"network", []string{"2001:db8::/32"}, "invalid_host_network"},
		"loopback":             {"network", []string{"127.0.0.0/16"}, "invalid_host_network"},
		"multicast":            {"network", []string{"224.0.0.0/24"}, "invalid_host_network"},
		"no group":             {"group", nil, "no_group"},
		"two groups":           {"group", groups, "invalid_input"},
		"unknown group":        {"group", []string{"99"}, ""},
		"excluded outside":     {"excluded", []string{"192.0.3.1"}, "invalid_excluded"},
		"excluded not address": {"excluded", []string{"192.0.2.0/28"}, "invalid_excluded"},
		"lifetime":             {"ttl", []string{"7"}, "invalid_ttl"},
	} {
		form := valid()
		form[change.field] = change.values
		response := env.post(t, "/networks", form)
		location := response.Header().Get("Location")
		if !strings.Contains(location, change.key) {
			t.Errorf("%s: %d %s", name, response.Code, location)
		}
	}
	if networks, err := env.server.Store.Q().ListNetworks(context.Background()); err != nil || len(networks) != 0 {
		t.Errorf("stored %+v, %v", networks, err)
	}
	if response := env.post(t, "/networks", valid()); !strings.Contains(response.Header().Get("Location"), "=saved") {
		t.Errorf("valid network: %s", response.Header().Get("Location"))
	}
	if response := env.post(t, "/networks", valid()); !strings.Contains(response.Header().Get("Location"), "=exists") {
		t.Errorf("the same network twice: %s", response.Header().Get("Location"))
	}
}
