package sharedstate

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/totp"
)

func open(t *testing.T) store.Queries {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.Second, store.Schema{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db.Q()
}

// TestUsersOfBothNodes: the partner gets the users of the directory service
// and the second factors, and loses what is gone.
func TestUsersOfBothNodes(t *testing.T) {
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	active, passive := open(t), open(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := active.CreateUser(ctx, "admin", string(hash), store.RolesOf(store.RoleAdmin), now)
	check(err)
	_, err = active.CreateDirectoryUser(ctx, "alice", store.RolesOf(store.RoleAdmin), now)
	check(err)
	secret := totp.NewSecret()
	recovery := []string{strings.Repeat("0a", 32), strings.Repeat("0b", 32)}
	check(active.SetSecondFactor(ctx, admin, store.SecondFactor{Secret: secret, Created: now, Recovery: recovery}))
	// On the passive node the name alice still belongs to a local user.
	local, err := passive.CreateUser(ctx, "alice", string(hash), store.RolesOf(store.RoleAdmin), now)
	check(err)
	check(passive.SetSystemAccess(ctx, local, true, now))

	exchange := func() []User {
		t.Helper()
		users, err := ReadUsers(ctx, active)
		check(err)
		var c Checker
		c.Users(users)
		check(c.Err())
		check(WriteUsers(ctx, passive, users, now))
		got, err := ReadUsers(ctx, passive)
		check(err)
		if !reflect.DeepEqual(got, users) {
			t.Fatalf("got %+v, want %+v", got, users)
		}
		return got
	}
	if got := exchange(); got[0].Factor == nil || got[0].Factor.Secret != secret || !got[1].Directory {
		t.Fatalf("%+v", got)
	}
	alice, err := passive.UserByName(ctx, "alice")
	check(err)
	if access, err := passive.SystemAccess(ctx, alice.ID); err != nil || access {
		t.Fatalf("user of the directory service with a system account: %v", err)
	}
	// A code used on the passive node stays used there.
	peer, err := passive.UserByName(ctx, "admin")
	check(err)
	check(passive.UseCodeStep(ctx, peer.ID, 100))
	check(active.UseRecoveryCode(ctx, admin, recovery[0]))
	if got := exchange(); len(got[0].Factor.Recovery) != 1 {
		t.Fatalf("%+v", got[0].Factor)
	}
	if err := passive.UseCodeStep(ctx, peer.ID, 100); err == nil {
		t.Error("the exchange allows a code twice")
	}
	check(active.DeleteSecondFactor(ctx, admin))
	if got := exchange(); got[0].Factor != nil {
		t.Fatalf("%+v", got[0])
	}
}

func TestUsersAreChecked(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	admin := User{Name: "admin", PasswordHash: string(hash), Role: string(store.RoleAdmin)}
	factor := SecondFactor{Secret: totp.NewSecret(), Created: 1}
	for name, users := range map[string][]User{
		"no password":              {admin, {Name: "bob", Role: "viewer"}},
		"directory with password":  {admin, {Name: "bob", Role: "viewer", PasswordHash: string(hash), Directory: true}},
		"only directory admins":    {{Name: "bob", Role: "admin", Directory: true}},
		"short secret":             {{Name: "admin", PasswordHash: string(hash), Role: "admin", Factor: &SecondFactor{Secret: "AAAA", Created: 1}}},
		"recovery code, no digest": {{Name: "admin", PasswordHash: string(hash), Role: "admin", Factor: &SecondFactor{Secret: factor.Secret, Created: 1, Recovery: []string{"x"}}}},
	} {
		var c Checker
		c.Users(users)
		if c.Err() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
