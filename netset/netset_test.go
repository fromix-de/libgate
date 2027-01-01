package netset

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func parse(t *testing.T, text string) []netip.Prefix {
	t.Helper()
	var set []netip.Prefix
	for _, field := range strings.Fields(text) {
		if address, err := netip.ParseAddr(field); err == nil {
			set = append(set, Host(address))
			continue
		}
		p, err := netip.ParsePrefix(field)
		if err != nil {
			t.Fatal(err)
		}
		set = append(set, p)
	}
	return set
}

func text(set []netip.Prefix) string {
	var fields []string
	for _, p := range set {
		fields = append(fields, String(p))
	}
	return strings.Join(fields, " ")
}

func TestReduce(t *testing.T) {
	for in, want := range map[string]string{
		"": "",
		"10.1.2.3 10.1.0.0/16 10.1.2.0/24 10.1.2.3": "10.1.0.0/16",
		"10.2.0.0/24 10.1.0.0/24":                   "10.1.0.0/24 10.2.0.0/24",
		"10.1.2.128/25 10.1.2.0/25":                 "10.1.2.0/25 10.1.2.128/25",
		"2001:db8::1 192.0.2.1":                     "192.0.2.1 2001:db8::1",
	} {
		set := parse(t, in)
		before := slices.Clone(set)
		if got := text(Reduce(set)); got != want {
			t.Errorf("Reduce(%q) = %q, want %q", in, got, want)
		}
		if !slices.Equal(set, before) {
			t.Errorf("Reduce(%q) changed its argument", in)
		}
	}
}

func TestSubtract(t *testing.T) {
	for _, c := range []struct{ set, remove, want string }{
		{"10.1.2.0/30", "", "10.1.2.0/30"},
		{"10.1.2.0/30", "10.1.2.1", "10.1.2.0 10.1.2.2/31"},
		{"10.1.2.0/30", "10.1.2.0 10.1.2.3", "10.1.2.1 10.1.2.2"},
		{"10.1.2.0/24", "10.1.0.0/16", ""},
		{"10.1.2.0/24", "10.1.2.0/24", ""},
		{"10.1.2.0/24 10.9.0.0/16", "10.1.2.128/25", "10.1.2.0/25 10.9.0.0/16"},
		{"10.1.2.3", "10.1.2.3", ""},
		{"10.1.2.3", "10.1.2.4 2001:db8::/32", "10.1.2.3"},
		{"2001:db8::/126", "2001:db8::2", "2001:db8::/127 2001:db8::3"},
	} {
		if got := text(Subtract(parse(t, c.set), parse(t, c.remove))); got != c.want {
			t.Errorf("Subtract(%q, %q) = %q, want %q", c.set, c.remove, got, c.want)
		}
	}
}

// Every address of the network is either in the result or removed.
func TestSubtractIsExact(t *testing.T) {
	set, remove := parse(t, "10.1.2.0/24"), parse(t, "10.1.2.0 10.1.2.7 10.1.2.64/27 10.1.2.255")
	result := Subtract(set, remove)
	for address := set[0].Addr(); set[0].Contains(address); address = address.Next() {
		if Contains(result, address) == Contains(remove, address) {
			t.Errorf("%s: in the result %v, removed %v", address, Contains(result, address), Contains(remove, address))
		}
	}
	if got := text(Reduce(result)); got != text(result) {
		t.Errorf("the result is not reduced: %s", text(result))
	}
}
