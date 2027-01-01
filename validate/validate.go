// Package validate contains strict allowlist validators for every value that
// is accepted from users, log files or DNS answers. Values that pass these
// validators are safe to be written into generated configuration files.
package validate

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Sentinel errors allow callers to map failures to user-facing messages.
var (
	ErrInvalidHostname     = errors.New("invalid hostname")
	ErrInvalidWildcard     = errors.New("invalid wildcard domain")
	ErrInvalidURL          = errors.New("invalid http url")
	ErrInvalidIP           = errors.New("invalid ip address")
	ErrInvalidHostAddress  = errors.New("invalid host address")
	ErrInvalidHostAddress6 = errors.New("invalid ipv6 host address")
	ErrInvalidGateway      = errors.New("invalid gateway")
	ErrInvalidNetwork      = errors.New("invalid network")
	ErrInvalidHostNetwork  = errors.New("invalid network of hosts")
	ErrInvalidPorts        = errors.New("invalid network cards")
	ErrInvalidVLAN         = errors.New("invalid vlan id")
	ErrNoServer            = errors.New("at least one server is required")
	ErrInvalidName         = errors.New("invalid name")
	ErrInvalidUsername     = errors.New("invalid username")
	ErrInvalidText         = errors.New("invalid text")
	ErrInvalidPath         = errors.New("invalid absolute path")
)

const (
	maxHostnameLength = 253
	maxURLLength      = 2048
	maxNameLength     = 64
)

var (
	labelPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	urlPathPattern  = regexp.MustCompile(`^/([A-Za-z0-9\-._~!$&'()*+,;=:@/]|%[0-9A-Fa-f]{2})*$`)
	namePattern     = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._&,()+:/-]*$`)
	usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	cardPattern     = regexp.MustCompile(`^[a-z]+[0-9]+$`)
	pathPattern     = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)
)

// Hostname validates a DNS hostname or an IPv4 literal and returns it in
// canonical lower-case form. Trailing dots, wildcards and IPv6 literals are
// rejected.
func Hostname(value string) (string, error) {
	host := strings.ToLower(value)
	if host == "" || len(host) > maxHostnameLength {
		return "", ErrInvalidHostname
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !addr.Is4() {
			return "", ErrInvalidHostname
		}
		return addr.String(), nil
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return "", ErrInvalidHostname
		}
	}
	if isNumeric(labels[len(labels)-1]) {
		return "", ErrInvalidHostname
	}
	return host, nil
}

// WildcardDomain validates a subdomain wildcard such as ".example.com".
// At least two labels are required so that whole top level domains can not be
// opened by accident.
func WildcardDomain(value string) (string, error) {
	if !strings.HasPrefix(value, ".") {
		return "", ErrInvalidWildcard
	}
	host, err := Hostname(value[1:])
	if err != nil || !strings.Contains(host, ".") {
		return "", ErrInvalidWildcard
	}
	if _, ipErr := netip.ParseAddr(host); ipErr == nil {
		return "", ErrInvalidWildcard
	}
	return "." + host, nil
}

// HTTPURL validates an unencrypted http URL of the form
// http://host[:port]/path without query string or fragment.
func HTTPURL(value string) (string, error) {
	return webURL(value, "http://", "")
}

// WebURL validates an http or https URL without query, fragment or user
// info and returns it in canonical form (lower-case scheme and host). The
// default port 443 of https URLs is removed because proxies omit it in the
// URLs it matches.
func WebURL(value string) (string, error) {
	if strings.HasPrefix(strings.ToLower(value), "https://") {
		return webURL(value, "https://", "443")
	}
	return HTTPURL(value)
}

func webURL(value, scheme, defaultPort string) (string, error) {
	if len(value) > maxURLLength || !strings.HasPrefix(strings.ToLower(value), scheme) {
		return "", ErrInvalidURL
	}
	rest := value[len(scheme):]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		return "", ErrInvalidURL
	}
	authority, path := rest[:slash], rest[slash:]
	host, port, hasPort := CutPort(authority)
	canonicalHost, err := URLHost(host)
	if err != nil {
		return "", ErrInvalidURL
	}
	if hasPort {
		if !validPort(port) {
			return "", ErrInvalidURL
		}
		if port != defaultPort {
			canonicalHost += ":" + port
		}
	}
	if !urlPathPattern.MatchString(path) {
		return "", ErrInvalidURL
	}
	return scheme + canonicalHost + path, nil
}

// IPAddress validates a single IPv4 or IPv6 address without zone and returns
// it in canonical form. IPv4-mapped IPv6 addresses are unmapped.
func IPAddress(value string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil || addr.Zone() != "" || !addr.IsValid() {
		return netip.Addr{}, ErrInvalidIP
	}
	return addr.Unmap(), nil
}

// HostIP validates the address of one host: IPAddress without the addresses
// that never belong to a single host.
func HostIP(value string) (netip.Addr, error) {
	addr, err := IPAddress(value)
	if err != nil || !singleHost(addr) {
		return netip.Addr{}, ErrInvalidIP
	}
	return addr, nil
}

// singleHost refuses the unspecified, multicast and reserved addresses.
func singleHost(addr netip.Addr) bool {
	if addr.Is4() {
		first := addr.As4()[0]
		return first != 0 && first < 224
	}
	return !addr.IsUnspecified() && !addr.IsMulticast()
}

// SplitServer splits "host" or "host:port"; an IPv6 address stands in
// brackets. Without a port it returns the default one.
func SplitServer(server, defaultPort string) (host, port string, err error) {
	if name, ok := strings.CutPrefix(server, "["); ok && strings.HasSuffix(name, "]") {
		host, port = strings.TrimSuffix(name, "]"), defaultPort
	} else if !strings.Contains(server, ":") {
		return server, defaultPort, nil
	} else if host, port, err = net.SplitHostPort(server); err != nil {
		return "", "", err
	}
	if strings.Contains(host, ":") != strings.HasPrefix(server, "[") {
		return "", "", ErrInvalidIP
	}
	return host, port, nil
}

// HostOrIPv6 validates the address of a server: what Hostname accepts, or an
// IPv6 literal without brackets.
func HostOrIPv6(value string) (string, error) {
	if addr, err := netip.ParseAddr(value); err == nil && addr.Is6() {
		if addr.Is4In6() || addr.Zone() != "" || !addr.IsGlobalUnicast() && !addr.IsLoopback() {
			return "", ErrInvalidIP
		}
		return addr.String(), nil
	}
	return Hostname(value)
}

// URLHost validates the host of a URL and returns it as URLs and Squid write
// it: what Hostname accepts, or an IPv6 address, which gets brackets if it has
// none.
func URLHost(value string) (string, error) {
	if !strings.Contains(value, ":") {
		return Hostname(value)
	}
	literal := value
	if inner, open := strings.CutPrefix(value, "["); open {
		var closed bool
		if literal, closed = strings.CutSuffix(inner, "]"); !closed {
			return "", ErrInvalidHostname
		}
	}
	address, err := HostOrIPv6(literal)
	if err != nil {
		return "", ErrInvalidHostname
	}
	return "[" + address + "]", nil
}

// CutPort splits "host:port" of a URL without checking either; the brackets
// of an IPv6 address stay with the host.
func CutPort(authority string) (host, port string, hasPort bool) {
	end := strings.IndexByte(authority, ']') + 1
	name, port, hasPort := strings.Cut(authority[end:], ":")
	return authority[:end] + name, port, hasPort
}

// HostAddress6 validates the IPv6 address of a network card with its prefix
// length, a global or unique local one in a network of at least 64 bits.
func HostAddress6(value string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(value))
	if err != nil || !p.Addr().Is6() || p.Addr().Is4In6() || !p.Addr().IsGlobalUnicast() || p.Bits() < 64 ||
		p.Bits() < 127 && p.Addr() == p.Masked().Addr() {
		return netip.Prefix{}, ErrInvalidHostAddress6
	}
	return p, nil
}

// Gateway validates the address of a router. A link-local IPv6 address needs
// the network card, "fe80::1%em1"; no other address has one.
func Gateway(value string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil || addr.Is4In6() || !singleHost(addr) || !addr.IsGlobalUnicast() && !(addr.Is6() && addr.IsLinkLocalUnicast()) ||
		(addr.Zone() != "") != addr.IsLinkLocalUnicast() || addr.Zone() != "" && !cardPattern.MatchString(addr.Zone()) {
		return netip.Addr{}, ErrInvalidGateway
	}
	return addr, nil
}

// HostAddress validates the IPv4 address of a network card with its prefix
// length. The address of the network itself and its broadcast address are
// refused, as are loopback, multicast and reserved addresses.
func HostAddress(value string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(value))
	if err != nil || !p.Addr().Is4() || p.Bits() < 8 || !singleHost(p.Addr()) || p.Addr().IsLoopback() {
		return netip.Prefix{}, ErrInvalidHostAddress
	}
	if p.Bits() <= 30 && (p.Addr() == p.Masked().Addr() || !p.Contains(p.Addr().Next())) {
		return netip.Prefix{}, ErrInvalidHostAddress
	}
	return p, nil
}

// Network validates a network with its prefix length.
func Network(value string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(value))
	if err != nil || p.Addr().Is4In6() {
		return netip.Prefix{}, ErrInvalidNetwork
	}
	return p, nil
}

// Prefix lengths of a network whose hosts are approved together: a larger one
// would approve more than anybody can oversee, a smaller one is a host.
const (
	minHostNetworkBits  = 16
	maxHostNetworkBits  = 31
	minHostNetworkBits6 = 48 // a site
	maxHostNetworkBits6 = 127
)

// HostNetwork validates a network of hosts. Address bits outside the
// prefix are refused, because the text would not say what is meant.
func HostNetwork(value string) (netip.Prefix, error) {
	p, err := Network(value)
	from, to := minHostNetworkBits, maxHostNetworkBits
	if p.Addr().Is6() {
		from, to = minHostNetworkBits6, maxHostNetworkBits6
	}
	if err != nil || p != p.Masked() || p.Bits() < from || p.Bits() > to || !singleHost(p.Addr()) || p.Addr().IsLoopback() ||
		p.Addr().Is6() && p.Addr().IsLinkLocalUnicast() {
		return netip.Prefix{}, ErrInvalidHostNetwork
	}
	return p, nil
}

// Name validates display names of groups, presets and client aliases.
func Name(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" || utf8.RuneCountInString(name) > maxNameLength || !namePattern.MatchString(name) {
		return "", ErrInvalidName
	}
	return name, nil
}

// OptionalName validates a name that may be empty.
func OptionalName(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", nil
	}
	return Name(value)
}

// Username validates login names.
func Username(value string) (string, error) {
	if !usernamePattern.MatchString(value) {
		return "", ErrInvalidUsername
	}
	return value, nil
}

// Text validates free text such as descriptions and notes. It must be valid
// UTF-8, must not exceed maxRunes and must not contain control characters.
func Text(value string, maxRunes int) (string, error) {
	text := strings.TrimSpace(value)
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxRunes {
		return "", ErrInvalidText
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return "", ErrInvalidText
		}
	}
	return text, nil
}

// AbsolutePath validates a configured file system path. Only a conservative
// character set is allowed so that paths can be embedded in generated configuration files.
func AbsolutePath(value string) error {
	if !pathPattern.MatchString(value) || strings.Contains(value, "..") || strings.Contains(value, "//") {
		return fmt.Errorf("%w: %q", ErrInvalidPath, value)
	}
	return nil
}

func validPort(port string) bool {
	number, err := strconv.Atoi(port)
	return err == nil && number >= 1 && number <= 65535 && strconv.Itoa(number) == port
}

func isNumeric(value string) bool {
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
