package directory

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/go-ldap/ldap/v3"

	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

var (
	// ErrRefused: name or password is wrong, or the user is in none of the
	// groups.
	ErrRefused = errors.New("refused by the directory service")
	// ErrNoGroup is ErrRefused for a user with the right password.
	ErrNoGroup = fmt.Errorf("%w: member of no group with access", ErrRefused)
	// ErrUnavailable: no server gave a usable answer.
	ErrUnavailable = errors.New("directory service unavailable")
)

// Identity is a user the directory service has confirmed.
type Identity struct {
	// Name is the login name in lower case, as the directory knows it.
	Name string
	// Roles are those of all groups the user belongs to.
	Roles store.Roles
}

// inChain is the matching rule of Active Directory that also finds members
// of nested groups.
const inChain = ":1.2.840.113556.1.4.1941:"

// Login checks name and password. resolver looks up the names of the servers.
func (c Config) Login(ctx context.Context, resolver *net.Resolver, name, password string) (Identity, error) {
	// Servers take an empty password for an anonymous login and accept it.
	name, err := validate.Username(strings.ToLower(name))
	if err != nil || password == "" {
		return Identity{}, ErrRefused
	}
	roots, err := c.roots()
	if err != nil {
		return Identity{}, err
	}
	var failed []error
	for _, server := range c.Servers {
		identity, err := c.ask(ctx, resolver, server, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, name, password)
		if err == nil || errors.Is(err, ErrRefused) {
			return identity, err
		}
		failed = append(failed, fmt.Errorf("%s: %w", server, err))
		if ctx.Err() != nil {
			break
		}
	}
	return Identity{}, fmt.Errorf("%w: %w", ErrUnavailable, errors.Join(failed...))
}

func (c Config) ask(ctx context.Context, resolver *net.Resolver, server string, config *tls.Config, name, password string) (Identity, error) {
	host, port, err := split(server)
	if err != nil {
		return Identity{}, err
	}
	dialer := &net.Dialer{Timeout: timeout, Resolver: resolver}
	if deadline, ok := ctx.Deadline(); ok {
		dialer.Deadline = deadline
	}
	address := url.URL{Scheme: "ldaps", Host: net.JoinHostPort(host, port)}
	config.ServerName = host
	conn, err := ldap.DialURL(address.String(), ldap.DialWithTLSDialer(config, dialer))
	if err != nil {
		return Identity{}, err
	}
	defer conn.Close()
	conn.SetTimeout(timeout)
	if err := conn.Bind(c.bindName(name), password); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) || ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) {
			return Identity{}, ErrRefused
		}
		return Identity{}, err
	}
	name, dn, err := c.user(conn, name)
	if err != nil {
		return Identity{}, err
	}
	var roles []store.Role
	for _, group := range c.Groups() {
		if group.DN == "" {
			continue
		}
		member, err := c.member(conn, group.DN, dn, name)
		if err != nil {
			return Identity{}, fmt.Errorf("group %s: %w", group.DN, err)
		}
		if !member {
			continue
		}
		roles = append(roles, group.Role)
		if group.Role == store.RoleAdmin {
			break // includes all others
		}
	}
	if len(roles) == 0 {
		return Identity{}, ErrNoGroup
	}
	return Identity{Name: name, Roles: store.RolesOf(roles...)}, nil
}

// bindName is what the user signs in to the server with.
func (c Config) bindName(name string) string {
	if c.Kind == KindAD {
		return name + "@" + c.Domain
	}
	return strings.Replace(c.UserDN, placeholder, ldap.EscapeDN(name), 1)
}

// user returns the name and the DN of the user signed in on conn. Active
// Directory accepts several names for one account and the same name may
// belong to another one, so the server is asked whose account it is.
func (c Config) user(conn *ldap.Conn, name string) (string, string, error) {
	if c.Kind != KindAD {
		return name, c.bindName(name), nil
	}
	who, err := conn.WhoAmI(nil)
	if err != nil {
		return "", "", fmt.Errorf("who am I: %w", err)
	}
	account, err := accountName(who.AuthzID)
	if err != nil {
		return "", "", err
	}
	base := "DC=" + strings.ReplaceAll(c.Domain, ".", ",DC=")
	found, err := conn.Search(ldap.NewSearchRequest(base, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, int(timeout.Seconds()), false,
		"(&(objectClass=user)(sAMAccountName="+ldap.EscapeFilter(account)+"))", []string{"1.1"}, nil))
	if err != nil {
		return "", "", fmt.Errorf("search of the user: %w", err)
	}
	if len(found.Entries) != 1 {
		return "", "", fmt.Errorf("search of the user: %d entries", len(found.Entries))
	}
	return account, found.Entries[0].DN, nil
}

// accountName reads the login name from an answer such as "u:DOMAIN\name".
func accountName(authzID string) (string, error) {
	_, account, ok := strings.Cut(authzID, `\`)
	if !ok || !strings.HasPrefix(authzID, "u:") {
		return "", fmt.Errorf("who am I: unexpected answer %q", authzID)
	}
	name, err := validate.Username(strings.ToLower(account))
	if err != nil {
		return "", fmt.Errorf("account name %q: %w", account, err)
	}
	return name, nil
}

// member reports whether the user belongs to a group. Active Directory also
// finds nested groups; other servers list the members by DN or by name.
func (c Config) member(conn *ldap.Conn, group, dn, name string) (bool, error) {
	if c.Kind == KindAD {
		// Only the server knows nested groups. The opposite question tells one
		// that ignores the filter from one that applies it.
		filter := "(member" + inChain + "=" + ldap.EscapeFilter(dn) + ")"
		entry, err := read(conn, group, filter)
		if err != nil || entry == nil {
			return false, err
		}
		entry, err = read(conn, group, "(!"+filter+")")
		return err == nil && entry == nil, err
	}
	// Compared here and not by a filter: some servers return the entry of a
	// single group whether the filter matches or not.
	entry, err := read(conn, group, "(objectClass=*)", "member", "uniqueMember", "memberUid")
	if err != nil || entry == nil {
		return false, err
	}
	user, err := ldap.ParseDN(dn)
	if err != nil {
		return false, err
	}
	for _, value := range append(entry.GetEqualFoldAttributeValues("member"), entry.GetEqualFoldAttributeValues("uniqueMember")...) {
		if member, err := ldap.ParseDN(value); err == nil && member.EqualFold(user) {
			return true, nil
		}
	}
	return slices.ContainsFunc(entry.GetEqualFoldAttributeValues("memberUid"), func(value string) bool { return strings.EqualFold(value, name) }), nil
}

// read returns an entry if the filter matches it, otherwise nil. Without
// attributes the answer names none.
func read(conn *ldap.Conn, dn, filter string, attributes ...string) (*ldap.Entry, error) {
	if len(attributes) == 0 {
		attributes = []string{"1.1"}
	}
	found, err := conn.Search(ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, int(timeout.Seconds()), false, filter, attributes, nil))
	if err != nil || len(found.Entries) == 0 {
		return nil, err
	}
	return found.Entries[0], nil
}
