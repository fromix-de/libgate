package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebInterfaceOrigin(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "https://proxy.example.lan:8443/settings/display", nil)
	request.RemoteAddr = "127.0.0.1:40000"
	cases := []struct {
		listen    string
		tls       bool
		origin    string
		reachable bool
	}{
		{"9443", true, "https://proxy.example.lan:9443", true},
		{"0.0.0.0:9443", true, "https://proxy.example.lan:9443", true},
		{"192.0.2.10:8443", true, "https://192.0.2.10:8443", true},
		{"127.0.0.1:8080", false, "http://127.0.0.1:8080", true},
		{"[::1]:8443", true, "https://[::1]:8443", true},
		{"192.0.2.10:8443 [2001:db8::1]:8443", true, "https://192.0.2.10:8443", true},
		{"[2001:db8::1]:8443 192.0.2.10:8443", true, "https://192.0.2.10:8443", true},
	}
	for _, c := range cases {
		origin, reachable := webInterfaceOrigin(request, c.listen, c.tls)
		if origin != c.origin || reachable != c.reachable {
			t.Errorf("%s: %q %v", c.listen, origin, reachable)
		}
	}
	request.Host = "[2001:db8::1]:8443"
	if origin, _ := webInterfaceOrigin(request, "192.0.2.10:9443 [2001:db8::1]:9443", true); origin != "https://[2001:db8::1]:9443" {
		t.Error(origin)
	}
}
