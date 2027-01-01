package directory_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/directory"
	"github.com/fromix-de/libgate/directory/directorytest"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

const (
	admins  = "CN=gate (admins),OU=Groups,DC=example,DC=org"
	viewers = "CN=gate-viewers,OU=Groups,DC=example,DC=org"
)

func activeDirectory(s *directorytest.Server) directory.Config {
	return directory.Config{Enabled: true, Kind: directory.KindAD, Servers: []string{s.Address}, Domain: "example.org",
		AdminGroup: admins, ViewerGroup: viewers, CA: s.CA}
}

func login(c directory.Config, name, password string) (directory.Identity, error) {
	return c.Login(context.Background(), net.DefaultResolver, name, password)
}

func TestActiveDirectory(t *testing.T) {
	server := directorytest.Start(t)
	c := activeDirectory(server)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	server.Set("alice@example.org", directorytest.User{Password: "right", Account: "Alice", DN: `CN=Müller\, Alice (IT),OU=Staff,DC=example,DC=org`, Groups: []string{admins, viewers}})
	server.Set("bob@example.org", directorytest.User{Password: "right", Account: "bob", DN: "CN=Bob,DC=example,DC=org", Groups: []string{viewers}})
	server.Set("carol@example.org", directorytest.User{Password: "right", Account: "carol", DN: "CN=Carol,DC=example,DC=org"})
	// The sign-in name of one account is that of another user.
	server.Set("dave@example.org", directorytest.User{Password: "right", Account: "bob", DN: "CN=Bob,DC=example,DC=org", Groups: []string{viewers}})
	server.Set("odd@example.org", directorytest.User{Password: "right", Account: "odd name", DN: "CN=Odd,DC=example,DC=org", Groups: []string{admins}})
	for _, want := range []struct {
		name, password string
		identity       directory.Identity
		err            error
	}{
		{"alice", "right", directory.Identity{Name: "alice", Roles: store.RolesOf(store.RoleAdmin)}, nil},
		{"ALICE", "right", directory.Identity{Name: "alice", Roles: store.RolesOf(store.RoleAdmin)}, nil},
		{"bob", "right", directory.Identity{Name: "bob", Roles: store.RolesOf(store.RoleViewer)}, nil},
		{"dave", "right", directory.Identity{Name: "bob", Roles: store.RolesOf(store.RoleViewer)}, nil},
		{"alice", "wrong", directory.Identity{}, directory.ErrRefused},
		{"alice", "", directory.Identity{}, directory.ErrRefused},
		{"nobody", "right", directory.Identity{}, directory.ErrRefused},
		{"carol", "right", directory.Identity{}, directory.ErrNoGroup},
		{"alice@example.org", "right", directory.Identity{}, directory.ErrRefused},
		{"*", "right", directory.Identity{}, directory.ErrRefused},
		{"odd", "right", directory.Identity{}, directory.ErrUnavailable},
	} {
		identity, err := login(c, want.name, want.password)
		if identity != want.identity || !errors.Is(err, want.err) {
			t.Errorf("%s: %+v, %v", want.name, identity, err)
		}
	}
	if filters := strings.Join(server.Filters(), "\n"); !strings.Contains(filters, ":1.2.840.113556.1.4.1941:") {
		t.Errorf("nested groups are not asked for:\n%s", filters)
	}
}

func TestOtherDirectory(t *testing.T) {
	server := directorytest.Start(t)
	c := directory.Config{Enabled: true, Kind: directory.KindLDAP, Servers: []string{server.Address}, UserDN: "uid={user},ou=people,dc=example,dc=org",
		ViewerGroup: viewers, CA: server.CA}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	dn := "uid=alice,ou=people,dc=example,dc=org"
	server.Set(dn, directorytest.User{Password: "right", DN: "UID=Alice, OU=People, DC=example, DC=org", Groups: []string{viewers, admins}})
	if identity, err := login(c, "alice", "right"); err != nil || identity != (directory.Identity{Name: "alice", Roles: store.RolesOf(store.RoleViewer)}) {
		t.Fatalf("%+v, %v", identity, err)
	}
	if _, err := login(c, "alice", "wrong"); !errors.Is(err, directory.ErrRefused) {
		t.Fatal(err)
	}
}

// TestCarelessServer: a server that ignores filters makes nobody a member.
func TestCarelessServer(t *testing.T) {
	server := directorytest.Start(t)
	server.Careless = true
	const dn = "uid=bob,ou=people,dc=example,dc=org"
	server.Set("bob@example.org", directorytest.User{Password: "right", Account: "bob", DN: dn + ",DC=example,DC=org"})
	server.Set(dn, directorytest.User{Password: "right", DN: dn})
	other := activeDirectory(server)
	other.Kind, other.UserDN = directory.KindLDAP, "uid={user},ou=people,dc=example,dc=org"
	for _, c := range []directory.Config{activeDirectory(server), other} {
		if identity, err := login(c, "bob", "right"); !errors.Is(err, directory.ErrNoGroup) {
			t.Errorf("%s: %+v, %v", c.Kind, identity, err)
		}
	}
}

// TestServers: the next server answers for one that does not, and a
// certificate of another CA or name is never accepted.
func TestServers(t *testing.T) {
	server, other := directorytest.Start(t), directorytest.Start(t)
	user := directorytest.User{Password: "right", Account: "alice", DN: "CN=Alice,DC=example,DC=org", Groups: []string{admins}}
	server.Set("alice@example.org", user)
	other.Set("alice@example.org", user)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	c := activeDirectory(server)
	c.Servers = []string{closed.Addr().String(), other.Address, server.Address}
	if _, err := login(c, "alice", "right"); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(server.Address)
	for _, servers := range [][]string{{other.Address}, {"localhost:" + port}, {closed.Addr().String()}} {
		c.Servers = servers
		if _, err := login(c, "alice", "right"); !errors.Is(err, directory.ErrUnavailable) {
			t.Errorf("%v: %v", servers, err)
		}
	}
}

// TestSilentServer: a server that accepts the connection but never answers
// is given up.
func TestSilentServer(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	c := activeDirectory(directorytest.Start(t))
	c.Servers = []string{silent.Addr().String()}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := c.Login(ctx, net.DefaultResolver, "alice", "right"); !errors.Is(err, directory.ErrUnavailable) || time.Since(started) > 3*time.Second {
		t.Fatalf("%v after %s", err, time.Since(started))
	}
}

func TestValidate(t *testing.T) {
	server := directorytest.Start(t)
	if err := directory.Defaults().Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (directory.Config{}).Validate(); err != nil {
		t.Fatalf("empty settings: %v", err)
	}
	for name, c := range map[string]struct {
		change func(*directory.Config)
		rule   string
	}{
		"kind":         {func(c *directory.Config) { c.Kind = "x" }, validate.RuleOneOf},
		"no server":    {func(c *directory.Config) { c.Servers = nil }, validate.RuleMissing},
		"many servers": {func(c *directory.Config) { c.Servers = make([]string, 6) }, validate.RuleTooMany},
		"server":       {func(c *directory.Config) { c.Servers = []string{"ldap://dc1"} }, validate.RuleServer},
		"port":         {func(c *directory.Config) { c.Servers = []string{"dc1.example.org:0"} }, validate.RuleServer},
		"IPv6":         {func(c *directory.Config) { c.Servers = []string{"2001:db8::1"} }, validate.RuleServer},
		"IPv6 link":    {func(c *directory.Config) { c.Servers = []string{"[fe80::1]:636"} }, validate.RuleServer},
		"brackets":     {func(c *directory.Config) { c.Servers = []string{"[192.0.2.1]:636"} }, validate.RuleServer},
		"domain":       {func(c *directory.Config) { c.Domain = "example" }, validate.RuleDomain},
		"no domain":    {func(c *directory.Config) { c.Domain = "" }, validate.RuleMissing},
		"no pattern":   {func(c *directory.Config) { c.Kind = directory.KindLDAP }, validate.RuleMissing},
		"pattern":      {func(c *directory.Config) { c.UserDN = "uid=user,dc=org" }, validate.RuleUserDN},
		"group":        {func(c *directory.Config) { c.AdminGroup = "admins" }, validate.RuleDN},
		"no group":     {func(c *directory.Config) { c.AdminGroup, c.ViewerGroup = "", "" }, validate.RuleMissing},
		"no CA":        {func(c *directory.Config) { c.CA = "" }, validate.RuleMissing},
		"CA":           {func(c *directory.Config) { c.CA = "x" }, validate.RuleCA},
		"CA and a key": {func(c *directory.Config) { c.CA += "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n" }, validate.RuleCA},
	} {
		config := activeDirectory(server)
		c.change(&config)
		field, ok := errors.AsType[*validate.FieldError](config.Validate())
		if !ok || field.Rule != c.rule {
			t.Errorf("%s: %v", name, config.Validate())
		}
	}
}

func TestTarget(t *testing.T) {
	c := directory.Config{Enabled: true, Servers: []string{"192.0.2.1", "192.0.2.2:3269", "192.0.2.1:636"}}
	if target := c.Target(); target.Any || strings.Join(target.Hosts, " ") != "192.0.2.1 192.0.2.2" || target.Ports != "636, 3269" {
		t.Errorf("%+v", target)
	}
	six := directory.Config{Enabled: true, Servers: []string{"[2001:db8::1]", "[2001:db8::2]:3269"}}
	if target := six.Target(); target.Any || strings.Join(target.Hosts, " ") != "2001:db8::1 2001:db8::2" || target.Ports != "636, 3269" {
		t.Errorf("%+v", target)
	}
	c.Servers = append(c.Servers, "dc1.example.org")
	if target := c.Target(); !target.Any || target.Hosts != nil {
		t.Errorf("%+v", target)
	}
	c.Enabled = false
	if target := c.Target(); target.Any || target.Hosts != nil || target.Ports != "" {
		t.Errorf("switched off: %+v", target)
	}
}

// TestGroupOfEveryRole: each group gives its own role, several add up.
func TestGroupOfEveryRole(t *testing.T) {
	server := directorytest.Start(t)
	dn := func(role store.Role) string { return "CN=" + string(role) + ",OU=Groups,DC=example,DC=org" }
	c := directory.Config{Enabled: true, Kind: directory.KindAD, Servers: []string{server.Address}, Domain: "example.org", CA: server.CA,
		AdminGroup: dn(store.RoleAdmin), SystemGroup: dn(store.RoleSystem), RulesGroup: dn(store.RoleRules),
		ApprovalGroup: dn(store.RoleApproval), AuditGroup: dn(store.RoleAudit), ViewerGroup: dn(store.RoleViewer)}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	check := func(want store.Roles, groups ...string) {
		t.Helper()
		server.Set("eve@example.org", directorytest.User{Password: "right", Account: "eve", DN: "CN=Eve,DC=example,DC=org", Groups: groups})
		if identity, err := login(c, "eve", "right"); err != nil || identity.Roles != want {
			t.Errorf("%v: %+v, %v", groups, identity, err)
		}
	}
	for _, role := range store.AllRoles {
		check(store.RolesOf(role), dn(role))
	}
	check(store.RolesOf(store.RoleApproval, store.RoleAudit), dn(store.RoleAudit), dn(store.RoleApproval))
}
