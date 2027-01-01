package config

import (
	"strings"
	"testing"
)

func TestValidateWebListen(t *testing.T) {
	cases := []struct {
		listen string
		tls    bool
		valid  bool
	}{
		{"8443", true, true},
		{"0.0.0.0:8443", true, true},
		{"192.0.2.10:8443", true, true},
		{"[::1]:8443", true, true},
		{"127.0.0.1:8080", false, true},
		{"8080", false, false},
		{"192.0.2.10:8080", false, false},
		{"0", true, false},
		{"70000", true, false},
		{"proxy:8443", true, false},
		{"192.0.2.10:0", true, false},
		{"192.0.2.10:8443 [2001:db8::1]:8443", true, true},
		{"[::1]:8080 127.0.0.1:8080", false, true},
		{"127.0.0.1:8080 [2001:db8::1]:8080", false, false},
		{"192.0.2.10:8443 [2001:db8::1]:8444", true, false},
		{"192.0.2.10:8443 192.0.2.11:8443", true, false},
		{"192.0.2.10:8443  [2001:db8::1]:8443", true, false},
		{"[fe80::1%em0]:8443", true, false},
		{"8443 [2001:db8::1]:8443", true, false},
		{"", true, false},
	}
	for _, c := range cases {
		if err := ValidateWebListen(c.listen, c.tls); (err == nil) != c.valid {
			t.Errorf("%s (tls %v): %v", c.listen, c.tls, err)
		}
	}
	for listen, want := range map[string]string{"8443": ":8443", "127.0.0.1:8443 [::1]:8443": "127.0.0.1:8443,[::1]:8443"} {
		if got := strings.Join(ListenAddresses(listen), ","); got != want || ListenPort(listen) != "8443" {
			t.Errorf("%s: %s, port %s", listen, got, ListenPort(listen))
		}
	}
}
