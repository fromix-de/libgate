package webui

import (
	"context"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

// TestUserChangesAskForThePassword: an open session alone neither creates an
// account nor takes one over.
func TestUserChangesAskForThePassword(t *testing.T) {
	env := newTestEnv(t)
	path := func(name string) string { return "/users/" + strconv.FormatInt(env.user(t, name).ID, 10) }
	own, viewer := env.user(t, "admin"), env.user(t, "viewer")
	const password = "another long password"
	for target, form := range map[string]url.Values{
		"/users":                   {"username": {"eve"}, "password": {password}, "role": {"viewer"}},
		path("admin"):              {"role": {"admin"}, "password": {password}},
		path("viewer"):             {"role": {"admin"}},
		path("viewer") + "/delete": {},
	} {
		for _, wrong := range []string{"", "wrong"} {
			form.Set("current_password", wrong)
			if location := env.post(t, target, form).Header().Get("Location"); location != "/users?err=bad_password" {
				t.Errorf("%s with %q: %q", target, wrong, location)
			}
		}
	}
	if env.user(t, "admin").PasswordHash != own.PasswordHash || env.user(t, "viewer").Roles != viewer.Roles {
		t.Error("user changed")
	}
	if _, err := env.server.Store.Q().UserByName(t.Context(), "eve"); err == nil {
		t.Error("user created")
	}
}

// TestDemotionWithdrawsSystemAccess: a user who loses the administrator
// role loses the system account and does not regain it with the role.
func TestDemotionWithdrawsSystemAccess(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	q := env.server.Store.Q()
	id, err := q.CreateUser(ctx, "bob", "$2a$10$abcdefghijklmnopqrstuv", store.RolesOf(store.RoleAdmin), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = q.SetSystemAccess(ctx, id, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	target := "/users/" + strconv.FormatInt(id, 10)
	if r := env.post(t, target, url.Values{"role": {"viewer"}}); r.Code != 303 {
		t.Fatalf("demote: %d", r.Code)
	}
	if access, _ := q.SystemAccess(ctx, id); access {
		t.Fatal("demoted user keeps system access")
	}
	env.post(t, target, url.Values{"role": {"admin"}})
	if access, _ := q.SystemAccess(ctx, id); access {
		t.Fatal("system access regained with the role")
	}
}
