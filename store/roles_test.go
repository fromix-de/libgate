package store

import "testing"

func TestRolesAreCanonical(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want Roles
	}{
		{[]string{"viewer"}, "viewer"},
		{[]string{"audit", "system"}, "system"},
		{[]string{"approval", "audit"}, "approval,audit"},
		{[]string{"rules, system"}, "system,rules"},
		{[]string{"rules", "system", "rules", ""}, "system,rules"},
		{[]string{"viewer", "admin", "rules"}, "admin"},
	} {
		if got, err := ParseRoles(c.in...); err != nil || got != c.want {
			t.Errorf("%q: %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", ",", "root", "admin,root", "Admin"} {
		if got, err := ParseRoles(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func TestRolesSeparateDuties(t *testing.T) {
	user := func(roles Roles) User { return User{Roles: roles} }
	if system := user("system"); system.MayEditRules() || system.MayApprove() || system.IsAdmin() {
		t.Error("the system management decides about rules")
	}
	if rules := user("rules"); rules.MayManageSystem() || rules.IsAdmin() {
		t.Error("the rule management changes the system")
	}
	// Together they are still no administrator.
	if both := user("system,rules"); both.IsAdmin() || both.MayGive("admin") || !both.MayGive("system,rules") {
		t.Error("wrong rights of two roles")
	}
	if unknown := user("future"); unknown.Roles.Rights() != 0 {
		t.Error("an unknown role allows something")
	}
	if user("system").MayGive("rules") || user("system").MayGive("system,approval") || !user("system").MayGive("audit") {
		t.Error("wrong roles to give out")
	}
}
