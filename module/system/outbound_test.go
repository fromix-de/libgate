package system

import (
	"reflect"
	"testing"
)

func TestOutbound(t *testing.T) {
	const rules = `block drop log all label "block.all"
pass out quick inet proto tcp from any to any port = 53 user = 53 flags S/SA modulate state (if-bound) label "out.dns"
pass out quick inet proto udp from any to <out_dns> port = 53 user = 53 keep state (if-bound) label "out.dns"
pass out quick on vio0 inet proto tcp from any to any port 1024:65535 user = 515 flags S/SA modulate state (if-bound) label "out.squid"
pass out quick on vio0 inet proto tcp from any to any port = 443 user = 515 flags S/SA modulate state (if-bound) label "out.squid"
pass out quick inet proto icmp all icmp-type echoreq keep state (if-bound) label "out.ping"
pass in quick on vio0 inet proto tcp from any to (self) port = 8443 flags S/SA keep state (if-bound)`
	var got []outboundRule
	for _, o := range outbound(rules) {
		got = append(got, *o)
	}
	want := []outboundRule{
		{label: "out.dns", users: []string{"53"}, protocols: []string{"tcp", "udp"}, tables: []string{"out_dns"}, ports: []string{"53"}},
		{label: "out.squid", users: []string{"515"}, protocols: []string{"tcp"}, ports: []string{"1024:65535", "443"}},
		{label: "out.ping", protocols: []string{"icmp"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestOutboundAddresses(t *testing.T) {
	tables := map[string][]string{"a": {"192.0.2.1"}, "open": {"0.0.0.0/0"}, "empty": nil}
	for name, c := range map[string]struct {
		tables []string
		hosts  int
		every  bool
	}{"no table": {nil, 0, true}, "address": {[]string{"a"}, 1, false}, "open": {[]string{"open"}, 1, true}, "empty": {[]string{"empty"}, 0, false}} {
		hosts, every := (&outboundRule{tables: c.tables}).addresses(tables)
		if len(hosts) != c.hosts || every != c.every {
			t.Errorf("%s: %v %v", name, hosts, every)
		}
	}
}
