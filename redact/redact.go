// Package redact hides secrets in configuration files before they are shown
// or documented. It is the only implementation: the file view of the web
// interface, gatectl and the system documentation use it.
//
// It knows the file formats of the products and of the OpenBSD files they
// document. When in doubt it hides more of a line than necessary.
package redact

import (
	"regexp"
	"strings"
)

// Mask replaces a hidden value.
const Mask = "********"

var (
	// secretKey matches a key whose name ends in a word for a secret and
	// that has a value: YAML, JSON and shell assignments. The rest of the
	// line is hidden. "min_password_length" and "PasswordAuthentication"
	// do not end in such a word.
	secretKey = regexp.MustCompile(`(?i)^(.*?[A-Za-z0-9_-]*(?:password|passwd|passphrase|passwort|kennwort|secret|token|psk|private_key|_hash|carp_pass)["']?[ \t]*[:=])[ \t]*(\S.*)$`)
	// login= of Squid's cache_peer holds "user:password".
	peerLogin = regexp.MustCompile(`(?i)(\blogin=)\S+`)
	// The HTTP proxy in shell files, also without a scheme: everything up to
	// the last "@", because a password may contain any character.
	proxyLogin = regexp.MustCompile(`(?i)(\bhttps?_proxy=['"]?(?:https?://)?).*@`)
	// Credentials in a URL: scheme://user:password@host.
	urlLogin = regexp.MustCompile(`(\b[A-Za-z][A-Za-z0-9+.-]*://)[^/\s@'"]+@`)
	// Secrets of hostname.if(5) that follow their keyword: WPA and WEP
	// keys, the CARP password, PPP keys, WireGuard keys; and of snmpd.conf(5).
	ifSecret = regexp.MustCompile(`(?i)(\b(?:wpakey|nwkey|authkey|enckey|community|peerkey|wgkey|wgpsk)[ \t]+)("[^"]*"|'[^']*'|\S+)`)
	carpPass = regexp.MustCompile(`(?i)(\bvhid\b.*\bpass[ \t]+)("[^"]*"|\S+)`)
	passVhid = regexp.MustCompile(`(?i)(\bpass[ \t]+)("[^"]*"|\S+)(.*\bvhid\b)`)
	// Password hashes of crypt(3), wherever they stand.
	cryptHash = regexp.MustCompile(`\$(?:2[abxy]?|5|6|argon2id?)\$[A-Za-z0-9./$=,+]+`)
	blockText = regexp.MustCompile(`^[|>][+-]?[0-9]?[+-]?\s*(?:#.*)?$`)
)

// Text returns content with the secrets replaced by Mask.
func Text(content string) string {
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	key := false // inside a PEM private key
	indent := -1 // indentation of a key whose secret is a YAML block
	for _, line := range lines {
		if key {
			key = !strings.Contains(line, "-----END")
			continue
		}
		if indent >= 0 {
			if strings.TrimSpace(line) == "" || indentation(line) > indent {
				continue
			}
			indent = -1
		}
		if strings.Contains(line, "-----BEGIN") && strings.Contains(line, "PRIVATE KEY") {
			out = append(out, Mask)
			key = !strings.Contains(line, "-----END")
			continue
		}
		if m := secretKey.FindStringSubmatch(line); m != nil && !emptyValue(m[2]) {
			if blockText.MatchString(m[2]) {
				indent = indentation(line)
			}
			out = append(out, m[1]+` "`+Mask+`"`)
			continue
		}
		line = peerLogin.ReplaceAllString(line, "${1}"+Mask)
		line = proxyLogin.ReplaceAllString(line, "${1}"+Mask+"@")
		line = urlLogin.ReplaceAllString(line, "${1}"+Mask+"@")
		line = ifSecret.ReplaceAllString(line, "${1}"+Mask)
		line = carpPass.ReplaceAllString(line, "${1}"+Mask)
		line = passVhid.ReplaceAllString(line, "${1}"+Mask+"${3}")
		line = cryptHash.ReplaceAllString(line, Mask)
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// emptyValue reports a value that is visibly not set.
func emptyValue(value string) bool {
	value = strings.TrimSpace(value)
	return value == `""` || value == "''" || strings.HasPrefix(value, "#")
}

func indentation(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }
