package redact

import (
	"strings"
	"testing"
)

func TestTextHidesSecrets(t *testing.T) {
	const secret = "S3cr3t"
	for _, in := range []string{
		"password: S3cr3t",
		"    password: \"a S3cr3t\"  # comment",
		"parent: {username: svc, password: S3cr3t}",
		`{"totp_secret": "S3cr3t"}`,
		"proxy_password: |\n  first\n  S3cr3t\n",
		"key: >-\npassword: >-\n    S3cr3t\n\n    S3cr3t",
		"ADMIN_HASH='S3cr3t'",
		"cache_peer proxy.example.org parent 8080 0 default name=sg_parent login=svc:S3cr3t",
		"cache_peer p parent 1 0 login=S3cr3t:x",
		"HTTP_PROXY='http://svc:S3cr3t@192.0.2.1:3128'",
		"HTTP_PROXY='svc:S3cr3t@192.0.2.1:3128'",
		"HTTP_PROXY='svc:a/S3cr3t@x@192.0.2.1:3128'",
		"export http_proxy='http://svc:a/S3cr3t@192.0.2.1:3128'",
		"CARP_PASS='S3cr3t'",
		"join lab wpakey S3cr3t",
		`nwid lab wpakey "a S3cr3t"`,
		"inet 192.0.2.5 255.255.255.0 192.0.2.255 vhid 1 carpdev em0 pass S3cr3t",
		"vhid 1 pass S3cr3t advskew 100",
		"pass S3cr3t vhid 1",
		`user "monitor" authkey "S3cr3t" auth hmac-sha256 enckey "S3cr3t" enc aes`,
		`read-only community "S3cr3t"`,
		"wgkey S3cr3t wgport 51820",
		"admin:$2b$12$S3cr3tabcdefghijklmnopqrstuv:1000",
		"-----BEGIN PRIVATE KEY-----\nS3cr3t\n-----END PRIVATE KEY-----",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nS3cr3t",
	} {
		if got := Text(in); strings.Contains(got, secret) || !strings.Contains(got, Mask) {
			t.Errorf("Text(%q) = %q", in, got)
		}
	}
}

func TestTextKeepsConfiguration(t *testing.T) {
	for _, in := range []string{
		"min_password_length: 12\nempty_password:\npassword: \"\"\n",
		"PasswordAuthentication no\nPermitRootLogin no\n",
		"pass in on $mgmt_if proto tcp from <mgmt> to any port 22\nblock log all\n",
		"permit nopass _patchgate as root cmd /usr/local/sbin/gatectl args web",
		"tls-key=/etc/ssl/private/ca.key\nkey_file: /etc/ssl/private/web.key",
		"url: https://www.example.org/path@1",
		"cache_ttl: 5m\nbcrypt_cost: 12",
	} {
		if got := Text(in); got != in {
			t.Errorf("Text(%q) = %q", in, got)
		}
	}
	if got := Text("password: x\nnext: 1\n"); got != "password: \""+Mask+"\"\nnext: 1\n" {
		t.Errorf("line after a secret: %q", got)
	}
}

func TestNewFile(t *testing.T) {
	if f := NewFile("/etc/a", "root:wheel", "0600", []byte("a\n")); f.Redacted || f.SHA256 != "87428fc522803d31065e7bce3cf03fe475096631e5e07bbd7a0fde60c4cf25c7" || f.Content != "a\n" {
		t.Errorf("plain file = %+v", f)
	}
	if f := NewFile("/etc/a", "", "", []byte("password: x\n")); !f.Redacted || f.SHA256 != "" {
		t.Errorf("file with a secret = %+v", f)
	}
}
