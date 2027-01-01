// Package directory signs users in with a directory service: Active Directory
// or another LDAP server. The user's own name and password open the
// connection, so that no service account is stored on the system. Only LDAPS
// with a verified certificate is used.
package directory

import (
	"crypto/x509"
	"encoding/pem"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

// Kinds of a directory service.
const (
	KindAD   = "ad"   // Active Directory
	KindLDAP = "ldap" // other LDAP servers, users found by the pattern UserDN
)

// Kinds are all kinds, the default first.
var Kinds = []string{KindAD, KindLDAP}

const (
	defaultPort = "636"
	maxServers  = 5
	maxDN       = 500
	maxCA       = 64 << 10
	// placeholder stands for the login name in UserDN.
	placeholder = "{user}"
)

// Config is the setup of the directory service. It holds no secret.
type Config struct {
	Enabled bool   `yaml:"enabled"`
	Kind    string `yaml:"kind"`
	// Servers are asked in this order, name or IP address with an optional
	// port, an IPv6 address in brackets. The certificate must be issued for this name or address.
	Servers []string `yaml:"servers"`
	// Domain is the DNS name of the domain of an Active Directory.
	Domain string `yaml:"domain"`
	// UserDN is the DN of a user with {user} for the login name, for other
	// LDAP servers.
	UserDN string `yaml:"user_dn"`
	// The DNs of the groups that may sign in, one for each role; "" for a role
	// nobody gets from the directory.
	AdminGroup    string `yaml:"admin_group"`
	SystemGroup   string `yaml:"system_group,omitempty"`
	RulesGroup    string `yaml:"rules_group,omitempty"`
	ApprovalGroup string `yaml:"approval_group,omitempty"`
	AuditGroup    string `yaml:"audit_group,omitempty"`
	ViewerGroup   string `yaml:"viewer_group"`
	// CA are the certificates, in PEM, that may sign those of the servers.
	CA string `yaml:"ca"`
}

// Group connects a role with the DN of a group.
type Group struct {
	Role store.Role
	DN   string
}

// Field is the name of the group in the settings and in the form.
func (g Group) Field() string { return string(g.Role) + "_group" }

// Groups returns the groups of all roles in the order of store.AllRoles, also
// those without a DN.
func (c Config) Groups() []Group {
	return []Group{{store.RoleAdmin, c.AdminGroup}, {store.RoleSystem, c.SystemGroup}, {store.RoleRules, c.RulesGroup},
		{store.RoleApproval, c.ApprovalGroup}, {store.RoleAudit, c.AuditGroup}, {store.RoleViewer, c.ViewerGroup}}
}

// Defaults is the setup of a new installation: switched off.
func Defaults() Config { return Config{Kind: KindAD} }

// Validate checks the setup. While it is switched off, incomplete values are
// accepted, malformed ones are not.
func (c Config) Validate() error {
	missing := func(field string, empty bool) error {
		if c.Enabled && empty {
			return validate.Field("directory."+field, validate.RuleMissing)
		}
		return nil
	}
	if c.Kind != "" && !slices.Contains(Kinds, c.Kind) || c.Enabled && c.Kind == "" {
		return validate.Field("directory.kind", validate.RuleOneOf, c.Kind)
	}
	if len(c.Servers) > maxServers {
		return validate.Field("directory.servers", validate.RuleTooMany, maxServers)
	}
	for _, server := range c.Servers {
		if _, _, err := split(server); err != nil {
			return validate.Field("directory.servers", validate.RuleServer, server)
		}
	}
	if err := missing("servers", len(c.Servers) == 0); err != nil {
		return err
	}
	if c.Domain != "" {
		if _, err := validate.Hostname(c.Domain); err != nil || !strings.Contains(c.Domain, ".") {
			return validate.Field("directory.domain", validate.RuleDomain, c.Domain)
		}
	}
	if err := missing("domain", c.Kind == KindAD && c.Domain == ""); err != nil {
		return err
	}
	if c.UserDN != "" && (strings.Count(c.UserDN, placeholder) != 1 || !validDN(strings.Replace(c.UserDN, placeholder, "x", 1))) {
		return validate.Field("directory.user_dn", validate.RuleUserDN)
	}
	if err := missing("user_dn", c.Kind == KindLDAP && c.UserDN == ""); err != nil {
		return err
	}
	anyGroup := false
	for _, group := range c.Groups() {
		anyGroup = anyGroup || group.DN != ""
		if group.DN != "" && !validDN(group.DN) {
			return validate.Field("directory."+group.Field(), validate.RuleDN, group.DN)
		}
	}
	if err := missing("admin_group", !anyGroup); err != nil {
		return err
	}
	if c.CA != "" {
		if _, err := c.roots(); err != nil {
			return err
		}
	}
	return missing("ca", c.CA == "")
}

func validDN(text string) bool {
	dn, err := ldap.ParseDN(text)
	return err == nil && len(dn.RDNs) > 0 && len(text) <= maxDN && !strings.ContainsAny(text, "\r\n\x00")
}

// split returns the name and the port of a server.
func split(server string) (host, port string, err error) {
	if host, port, err = validate.SplitServer(server, defaultPort); err != nil {
		return "", "", err
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", "", validate.ErrInvalidHostname
	}
	_, err = validate.HostOrIPv6(host)
	return host, port, err
}

// roots returns the CA certificates.
func (c Config) roots() (*x509.CertPool, error) {
	pool, rest, count := x509.NewCertPool(), []byte(strings.TrimSpace(c.CA)), 0
	refused := validate.Field("directory.ca", validate.RuleCA)
	if len(rest) > maxCA {
		return nil, refused
	}
	for len(rest) > 0 {
		block, next := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, refused
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !certificate.IsCA {
			return nil, refused
		}
		pool.AddCert(certificate)
		rest, count = []byte(strings.TrimSpace(string(next))), count+1
	}
	if count == 0 {
		return nil, refused
	}
	return pool, nil
}

// Authorities describes the CA certificates for display.
func (c Config) Authorities() []*cert.Certificate { return cert.Authorities(c.CA) }

// Target returns the connections the packet filter must allow, the zero value
// while the service is switched off. A server given by name can have any
// address.
func (c Config) Target() gatectl.Target {
	var target gatectl.Target
	if !c.Enabled {
		return target
	}
	var ports []string
	for _, server := range c.Servers {
		host, port, err := split(server)
		if err != nil {
			continue
		}
		if _, err := netip.ParseAddr(host); err != nil {
			target.Any = true
		} else if !slices.Contains(target.Hosts, host) {
			target.Hosts = append(target.Hosts, host)
		}
		if !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	if target.Any {
		target.Hosts = nil
	}
	target.Ports = strings.Join(ports, ", ")
	return target
}

// timeout limits the connection to a server and each of its answers.
const timeout = 5 * time.Second
