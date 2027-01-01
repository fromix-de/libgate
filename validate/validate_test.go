package validate

import "testing"

func TestHostname(t *testing.T) {
	valid := map[string]string{
		"deb.debian.org":     "deb.debian.org",
		"Example.COM":        "example.com",
		"xn--bcher-kva.de":   "xn--bcher-kva.de",
		"intranet":           "intranet",
		"203.0.113.1":        "203.0.113.1",
		"a-b.c-d.example.io": "a-b.c-d.example.io",
	}
	for input, want := range valid {
		got, err := Hostname(input)
		if err != nil || got != want {
			t.Errorf("Hostname(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := []string{
		"", ".example.com", "example.com.", "-a.com", "a-.com", "a..com", "exa mple.com",
		"example.com\nhttp_access allow all", "example.com\"", "*.example.com", "::1", "1.2.3", "a_b.com",
		"example.123",
	}
	for _, input := range invalid {
		if _, err := Hostname(input); err == nil {
			t.Errorf("Hostname(%q) accepted", input)
		}
	}
}

func TestWildcardDomain(t *testing.T) {
	if got, err := WildcardDomain(".Debian.org"); err != nil || got != ".debian.org" {
		t.Fatalf("WildcardDomain = %q, %v", got, err)
	}
	for _, input := range []string{"debian.org", ".com", ".", "..debian.org", ".203.0.113.1", ".a b.org"} {
		if _, err := WildcardDomain(input); err == nil {
			t.Errorf("WildcardDomain(%q) accepted", input)
		}
	}
}

func TestHTTPURL(t *testing.T) {
	valid := map[string]string{
		"http://Example.com/":                  "http://example.com/",
		"http://example.com:8080/a/b.deb":      "http://example.com:8080/a/b.deb",
		"HTTP://example.com/p%20q~x":           "http://example.com/p%20q~x",
		"http://203.0.113.1/pool/main/a_b.deb": "http://203.0.113.1/pool/main/a_b.deb",
	}
	for input, want := range valid {
		got, err := HTTPURL(input)
		if err != nil || got != want {
			t.Errorf("HTTPURL(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := []string{
		"https://example.com/", "http://example.com", "http://example.com/a?b=c", "http://example.com/a#x",
		"http://example.com/a b", "http://example.com/%zz", "http://example.com:0/", "http://example.com:080/",
		"http://example.com/\n", "http://user@example.com/", "http:///path",
	}
	for _, input := range invalid {
		if _, err := HTTPURL(input); err == nil {
			t.Errorf("HTTPURL(%q) accepted", input)
		}
	}
}

func TestIPAddress(t *testing.T) {
	cases := map[string]string{"203.0.113.1": "203.0.113.1", "::ffff:203.0.113.1": "203.0.113.1", "2001:DB8::1": "2001:db8::1"}
	for input, want := range cases {
		got, err := IPAddress(input)
		if err != nil || got.String() != want {
			t.Errorf("IPAddress(%q) = %v, %v; want %s", input, got, err, want)
		}
	}
	for _, input := range []string{"", "203.0.113.0/24", "fe80::1%em0", "host"} {
		if _, err := IPAddress(input); err == nil {
			t.Errorf("IPAddress(%q) accepted", input)
		}
	}
}

func TestNamesAndText(t *testing.T) {
	for _, input := range []string{"Büro-Clients 2", "Debian Updates & Security", "OpenBSD Base, Syspatch & Packages"} {
		if _, err := Name(input); err != nil {
			t.Errorf("Name(%q) rejected: %v", input, err)
		}
	}
	for _, input := range []string{"", " ", "-x", "a\nb", "a<b", `a"b`, "a'b"} {
		if _, err := Name(input); err == nil {
			t.Errorf("Name(%q) accepted", input)
		}
	}
	if _, err := Username("Admin"); err == nil {
		t.Error("Username accepted upper case")
	}
	if _, err := Text("line\nbreak", 100); err == nil {
		t.Error("Text accepted a control character")
	}
	if err := AbsolutePath("/etc/service/../passwd"); err == nil {
		t.Error("AbsolutePath accepted traversal")
	}
	if err := AbsolutePath("/etc/service/conf.d"); err != nil {
		t.Errorf("AbsolutePath rejected valid path: %v", err)
	}
}

func TestWebURL(t *testing.T) {
	valid := map[string]string{
		"https://GitHub.com/acme/":     "https://github.com/acme/",
		"HTTPS://example.com:443/a":    "https://example.com/a",
		"https://example.com:8443/a.b": "https://example.com:8443/a.b",
		"http://example.com/":          "http://example.com/",
	}
	for input, want := range valid {
		got, err := WebURL(input)
		if err != nil || got != want {
			t.Errorf("WebURL(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"https://example.com", "https://example.com/a?b", "ftp://example.com/", "https://user@example.com/", "https://example.com:99999/"} {
		if _, err := WebURL(input); err == nil {
			t.Errorf("WebURL(%q) accepted", input)
		}
	}
}

func TestIPv6(t *testing.T) {
	for value, want := range map[string]bool{
		"fd00::7/64": true, "2001:db8::7/128": true, "fd00::/127": true, " fd00::7/64 ": true,
		"fd00::/64": false, "fd00::7/63": false, "fd00::7": false, "fe80::7/64": false, "ff02::1/64": false, "::1/128": false, "::ffff:192.0.2.1/128": false, "192.0.2.1/24": false,
	} {
		if _, err := HostAddress6(value); (err == nil) != want {
			t.Errorf("HostAddress6(%q): %v", value, err)
		}
	}
	for value, want := range map[string]bool{
		"192.0.2.1": true, "fd00::1": true, "fe80::1%em1": true,
		"fe80::1": false, "fd00::1%em1": false, "192.0.2": false, "::": false, "127.0.0.1": false, "ff02::1": false, "fe80::1%em1 x": false, "169.254.1.1": false, "240.0.0.1": false, "0.1.2.3": false,
	} {
		if _, err := Gateway(value); (err == nil) != want {
			t.Errorf("Gateway(%q): %v", value, err)
		}
	}
	for value, want := range map[string]string{
		"2001:DB8:0::7": "2001:db8::7", "log.Example.org": "log.example.org", "192.0.2.1": "192.0.2.1",
		"[2001:db8::7]": "", "fe80::1%em1": "", "fe80::1": "", "::": "", "::ffff:192.0.2.1": "",
	} {
		if got, err := HostOrIPv6(value); got != want || (err == nil) != (want != "") {
			t.Errorf("HostOrIPv6(%q) = %q, %v", value, got, err)
		}
	}
	for value, want := range map[string]bool{
		"fd00:0:0:1::/64": true, "2001:db8::/48": true, "fd00::/127": true,
		"2001:db8::/47": false, "fd00::1/64": false, "fd00::1/128": false, "fe80::/64": false, "ff02::/64": false, "::/64": false,
	} {
		if _, err := HostNetwork(value); (err == nil) != want {
			t.Errorf("HostNetwork(%q): %v", value, err)
		}
	}
}

func TestPrefixes(t *testing.T) {
	for value, want := range map[string]bool{
		"192.0.2.10/24": true, " 192.0.2.10/24 ": true, "192.0.2.10/32": true, "192.0.2.0/31": true,
		"192.0.2.10": false, "192.0.2.10/": false, "192.0.2.10/33": false, "192.0.2.10/7": false, "192.0.2.256/24": false,
		"192.0.2.0/24": false, "192.0.2.255/24": false, "240.0.0.1/24": false, "0.0.0.1/24": false, "255.255.255.255/24": false, "2001:db8::1/64": false, "": false,
	} {
		if _, err := HostAddress(value); (err == nil) != want {
			t.Errorf("HostAddress(%q): %v", value, err)
		}
	}
	for value, want := range map[string]bool{"0.0.0.0/0": true, "10.0.0.0/8": true, "10.0.0.0": false, "2001:db8::/32": true, "::/0": true, "::ffff:10.0.0.0/104": false} {
		if _, err := Network(value); (err == nil) != want {
			t.Errorf("Network(%q): %v", value, err)
		}
	}
}

func TestURLHost(t *testing.T) {
	for value, want := range map[string]string{
		"2001:DB8:0::7": "[2001:db8::7]", "[2001:db8::7]": "[2001:db8::7]", "log.Example.org": "log.example.org", "192.0.2.1": "192.0.2.1",
		"[2001:db8::7": "", "2001:db8::7]": "", "[192.0.2.1]": "", "[log.example.org]": "", "fe80::1%em1": "", "ff02::1": "", "::ffff:192.0.2.1": "", "a:80": "", "": "",
	} {
		if got, err := URLHost(value); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v", value, got, err)
		}
	}
}

func TestIPv6URL(t *testing.T) {
	for value, want := range map[string]string{
		"http://[2001:DB8::7]/a": "http://[2001:db8::7]/a", "https://[2001:db8::7]:443/": "https://[2001:db8::7]/", "https://[2001:db8::7]:8443/a": "https://[2001:db8::7]:8443/a",
		"http://2001:db8::7/": "", "http://[2001:db8::7/": "", "http://[2001:db8::7]x/": "", "http://[2001:db8::7]:x/": "",
	} {
		if got, err := WebURL(value); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v", value, got, err)
		}
	}
}

func TestCutPort(t *testing.T) {
	for value, want := range map[string][2]string{"a:1": {"a", "1"}, "a": {"a", ""}, "[::1]:2": {"[::1]", "2"}, "[::1]": {"[::1]", ""}} {
		host, port, has := CutPort(value)
		if host != want[0] || port != want[1] || has != (port != "") {
			t.Errorf("%q: %q, %q, %v", value, host, port, has)
		}
	}
}
