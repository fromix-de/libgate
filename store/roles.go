package store

import (
	"fmt"
	"slices"
	"strings"
)

// Role is a task in the web interface. The roles are fixed: each stands for
// a set of rights, and a user can have several.
type Role string

// Supported roles.
const (
	RoleAdmin    Role = "admin"    // everything
	RoleSystem   Role = "system"   // the system: network, users, updates, backup
	RoleRules    Role = "rules"    // groups, rules and lists, approvals included
	RoleApproval Role = "approval" // approves hosts and open requests
	RoleAudit    Role = "audit"    // reads everything, changes nothing
	RoleViewer   Role = "viewer"   // reads the overview, the log and the statistics
)

// AllRoles lists the roles in display order.
var AllRoles = []Role{RoleAdmin, RoleSystem, RoleRules, RoleApproval, RoleAudit, RoleViewer}

// Right is what a page or an action asks for, a set of bits.
type Right uint8

// The rights. Every signed-in user has the empty right.
const (
	RightApprove  Right = 1 << iota // approve hosts, networks and requests
	RightRules                      // groups, rules, lists and the settings of the product
	RightSystem                     // the settings of the system
	RightSettings                   // read all settings
	RightAudit                      // read the audit log and the system documentation
	RightAdmin                      // what equals the rights of root or gives out rights
)

var roleRights = map[Role]Right{
	RoleAdmin:    RightApprove | RightRules | RightSystem | RightSettings | RightAudit | RightAdmin,
	RoleSystem:   RightSystem | RightSettings | RightAudit,
	RoleRules:    RightRules | RightApprove | RightSettings | RightAudit,
	RoleApproval: RightApprove,
	RoleAudit:    RightSettings | RightAudit,
	RoleViewer:   0,
}

// Roles are the roles of a user in their stored form: the names in the order
// of AllRoles, separated by commas, without roles another one includes. Equal
// sets are equal strings.
type Roles string

// ParseRoles reads role names; a value can hold several separated by commas.
// At least one role is needed and unknown ones are refused.
func ParseRoles(values ...string) (Roles, error) {
	var list []Role
	for name := range strings.SplitSeq(strings.Join(values, ","), ",") {
		role := Role(strings.TrimSpace(name))
		if role == "" {
			continue
		}
		if !slices.Contains(AllRoles, role) {
			return "", fmt.Errorf("unknown role %q", name)
		}
		list = append(list, role)
	}
	if len(list) == 0 {
		return "", fmt.Errorf("no role")
	}
	return RolesOf(list...), nil
}

// RolesOf returns the set of the given roles.
func RolesOf(list ...Role) Roles {
	var names []string
	for _, role := range AllRoles {
		included := slices.ContainsFunc(list, func(other Role) bool {
			return other != role && roleRights[other]&roleRights[role] == roleRights[role]
		})
		if slices.Contains(list, role) && !included {
			names = append(names, string(role))
		}
	}
	return Roles(strings.Join(names, ","))
}

// List returns the single roles.
func (r Roles) List() []Role {
	var list []Role
	for name := range strings.SplitSeq(string(r), ",") {
		if name != "" {
			list = append(list, Role(name))
		}
	}
	return list
}

// Has reports whether role is one of the roles itself.
func (r Roles) Has(role Role) bool { return slices.Contains(r.List(), role) }

// Rights returns everything the roles allow. An unknown role allows nothing.
func (r Roles) Rights() Right {
	var rights Right
	for _, role := range r.List() {
		rights |= roleRights[role]
	}
	return rights
}

// May reports whether the user has a right.
func (u User) May(right Right) bool { return u.Roles.Rights()&right == right }

// The rights by name, for templates.

// IsAdmin reports whether the user has all rights.
func (u User) IsAdmin() bool { return u.May(RightAdmin) }

// MayApprove reports whether the user approves hosts and requests.
func (u User) MayApprove() bool { return u.May(RightApprove) }

// MayEditRules reports whether the user changes rules, lists and groups.
func (u User) MayEditRules() bool { return u.May(RightRules) }

// MayManageSystem reports whether the user changes the system.
func (u User) MayManageSystem() bool { return u.May(RightSystem) }

// MayReadSettings reports whether the user sees the settings.
func (u User) MayReadSettings() bool { return u.May(RightSettings) }

// MayAudit reports whether the user reads the audit log.
func (u User) MayAudit() bool { return u.May(RightAudit) }

// MayGive reports whether the user may give out roles or take them away:
// only those whose rights the user has. Otherwise managing users would lead
// to every right.
func (u User) MayGive(roles Roles) bool { return u.May(roles.Rights()) }
