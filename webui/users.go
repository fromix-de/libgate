package webui

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

type usersPage struct {
	Users []store.User
	Roles []roleOption
	// SystemAccounts is set when the system module manages personal
	// system accounts (gateOS): a new administrator can get one at once.
	SystemAccounts bool
	// Values and Defaults have the rules for passwords, Error is the reason
	// they were refused.
	Values, Defaults settings.Values
	Error            string
}

// IdleMinutes and MaxHours are the limits of a session as the form shows them.
func (usersPage) IdleMinutes(v settings.Values) int { return int(v.Auth.SessionIdle.Minutes()) }
func (usersPage) MaxHours(v settings.Values) int    { return int(v.Auth.SessionMax.Hours()) }

// roleOption is a role in a form; Allowed says whether the user may give it.
type roleOption struct {
	Role    store.Role
	Allowed bool
}

// RoleNames returns the roles for display.
func RoleNames(t i18n.Translator, roles store.Roles) string {
	var names []string
	for _, role := range roles.List() {
		names = append(names, t.T("role."+string(role)))
	}
	return strings.Join(names, ", ")
}

// RoleNames returns the roles of a user for display.
func (p Page) RoleNames(roles store.Roles) string { return RoleNames(p.L, roles) }

// systemModule names the module that manages personal system accounts.
const systemModule = "system"

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	s.showUsers(w, r, http.StatusOK, s.Settings.Common(), "")
}

// showUsers shows the users and, with values, the rules for passwords.
func (s *Server) showUsers(w http.ResponseWriter, r *http.Request, status int, values settings.Values, message string) {
	users, err := s.Store.Q().ListUsers(r.Context())
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	var options []roleOption
	for _, role := range store.AllRoles {
		options = append(options, roleOption{role, CurrentUser(r).MayGive(store.RolesOf(role))})
	}
	s.Renderer.Render(w, r, status, "users", "nav.users", usersPage{Users: users, Roles: options,
		SystemAccounts: slices.Contains(s.Modules.Names(), systemModule), Values: values, Error: message,
		Defaults: settings.FromConfig(s.Settings.CommonBase(), s.Product.NotifyEvents)})
}

// checkPassword enforces the configured password policy.
func (s *Server) checkPassword(password string) error {
	if utf8.RuneCountInString(password) < s.conf().Auth.MinPasswordLength || len(password) > store.MaxPasswordBytes {
		return errWeakPassword
	}
	return nil
}

// postedRoles reads the roles of a form. Users can only give out roles whose
// rights they have themselves.
func postedRoles(r *http.Request) (store.Roles, error) {
	if err := r.ParseForm(); err != nil {
		return "", ErrInvalidInput
	}
	roles, err := store.ParseRoles(r.PostForm["role"]...)
	if err != nil {
		return "", errNoRole
	}
	if !CurrentUser(r).MayGive(roles) {
		return "", errRoleBeyond
	}
	return roles, nil
}

// managedUser returns the user a request changes. Users with roles the
// signed-in user could not give out are out of reach: whoever sets their
// password could sign in with their rights.
func managedUser(ctx context.Context, q store.Queries, r *http.Request, id int64) (store.User, error) {
	user, err := q.UserByID(ctx, id)
	if err == nil && !CurrentUser(r).MayGive(user.Roles) {
		err = errRoleBeyond
	}
	return user, err
}

// confirmUserChange asks for the password of the signed-in user: an open
// session alone must not be enough to take over an account or to create one.
// It is sent as current_password, since the form can carry a new password.
func (s *Server) confirmUserChange(w http.ResponseWriter, r *http.Request) bool {
	if err := s.Reauthenticate(r, r.PostFormValue("current_password")); err != nil {
		s.Fail(w, r, usersPath, err)
		return false
	}
	return true
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	username, err := validate.Username(r.PostFormValue("username"))
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	roles, err := postedRoles(r)
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	password := r.PostFormValue("password")
	if err := s.checkPassword(password); err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	system := r.PostFormValue("system_account") == "1" && roles.Has(store.RoleAdmin) &&
		slices.Contains(s.Modules.Names(), systemModule)
	if !s.confirmUserChange(w, r) {
		return
	}
	hash, err := HashPassword(password, s.conf().Auth.BcryptCost)
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	err = Change(s, r, s.Store.InTx, "user.create", func(ctx context.Context, q store.Queries) (string, error) {
		id, err := q.CreateUser(ctx, username, hash, roles, s.Now())
		if err == nil && system {
			err = q.SetSystemAccess(ctx, id, true, s.Now())
		}
		return fmt.Sprintf("%s role=%s system_account=%t", username, roles, system), err
	})
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	s.redirectUserChanged(w, r, usersPath, username, "saved")
}

// redirectUserChanged tells the modules about a changed user and warns
// when a module, e.g. the system account, did not follow.
func (s *Server) redirectUserChanged(w http.ResponseWriter, r *http.Request, target, username, okKey string) {
	if err := s.Modules.UserChanged(r, username); err != nil {
		http.Redirect(w, r, WithParam(target, "err", "system_sync"), http.StatusSeeOther)
		return
	}
	Redirect(w, r, target, okKey)
}

// handleUpdateUser changes the roles and optionally resets the password.
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request, id int64) {
	roles, err := postedRoles(r)
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	password := r.PostFormValue("password")
	if password != "" {
		if err := s.checkPassword(password); err != nil {
			s.Fail(w, r, usersPath, err)
			return
		}
	}
	if !s.confirmUserChange(w, r) {
		return
	}
	var hash string
	if password != "" {
		if hash, err = HashPassword(password, s.conf().Auth.BcryptCost); err != nil {
			s.Fail(w, r, usersPath, err)
			return
		}
	}
	var username string
	err = Change(s, r, s.Store.InTx, "user.update", func(ctx context.Context, q store.Queries) (string, error) {
		user, err := managedUser(ctx, q, r, id)
		if err != nil {
			return "", err
		}
		username = user.Username
		if user.Directory {
			return "", ErrInvalidInput // the directory service decides on both
		}
		if err := keepAnAdmin(ctx, q, user, roles); err != nil {
			return "", err
		}
		if err := q.SetUserRoles(ctx, id, roles); err != nil {
			return "", err
		}
		// Only administrators have a system account; a demoted user
		// loses it and does not regain it silently with the role.
		if !roles.Has(store.RoleAdmin) {
			if err := q.SetSystemAccess(ctx, id, false, s.Now()); err != nil {
				return "", err
			}
		}
		if hash != "" {
			if err := q.SetUserPassword(ctx, id, hash); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("%s role=%s password_reset=%t", user.Username, roles, hash != ""), nil
	})
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	// A changed own password keeps this session, changed roles end it.
	if id == CurrentUser(r).ID && roles == CurrentUser(r).Roles {
		if err := s.Auth.renew(r); err != nil {
			s.Logger.Error("keeping the session failed", "error", err)
		}
	}
	s.redirectUserChanged(w, r, usersPath, username, "saved")
}

// keepAnAdmin refuses to remove the role of the last administrator.
func keepAnAdmin(ctx context.Context, q store.Queries, user store.User, newRoles store.Roles) error {
	if !user.IsAdmin() || user.Directory || newRoles.Has(store.RoleAdmin) {
		return nil
	}
	admins, err := q.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if admins <= 1 {
		return errLastAdmin
	}
	return nil
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request, id int64) {
	if id == CurrentUser(r).ID {
		s.Fail(w, r, usersPath, ErrInvalidInput)
		return
	}
	if !s.confirmUserChange(w, r) {
		return
	}
	var username string
	err := Change(s, r, s.Store.InTx, "user.delete", func(ctx context.Context, q store.Queries) (string, error) {
		user, err := managedUser(ctx, q, r, id)
		if err != nil {
			return "", err
		}
		username = user.Username
		if err := keepAnAdmin(ctx, q, user, ""); err != nil {
			return "", err
		}
		return username, q.DeleteUser(ctx, id)
	})
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	s.redirectUserChanged(w, r, usersPath, username, "deleted")
}

// handleUpdateAccount lets every user change their language and password.
func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	user := CurrentUser(r)
	language := r.PostFormValue("language")
	if language != "" && !s.Catalog.Has(language) {
		s.Fail(w, r, accountPath, ErrInvalidInput)
		return
	}
	newPassword := r.PostFormValue("new_password")
	var hash string
	if newPassword != "" {
		if user.Directory {
			s.Fail(w, r, accountPath, ErrInvalidInput)
			return
		}
		if err := s.Reauthenticate(r, r.PostFormValue("current_password")); err != nil {
			s.Fail(w, r, accountPath, err)
			return
		}
		if err := s.checkPassword(newPassword); err != nil {
			s.Fail(w, r, accountPath, err)
			return
		}
		var err error
		if hash, err = HashPassword(newPassword, s.conf().Auth.BcryptCost); err != nil {
			s.Fail(w, r, accountPath, err)
			return
		}
	}
	err := Change(s, r, s.Store.InTx, "account.update", func(ctx context.Context, q store.Queries) (string, error) {
		err := q.SetUserLanguage(ctx, user.ID, language)
		if err == nil && hash != "" {
			err = q.SetUserPassword(ctx, user.ID, hash)
		}
		return fmt.Sprintf("language=%q password_changed=%t", language, hash != ""), err
	})
	if err != nil {
		s.Fail(w, r, accountPath, err)
		return
	}
	if hash != "" {
		if err := s.Auth.renew(r); err != nil {
			s.Logger.Error("keeping the session failed", "error", err)
		}
		s.redirectUserChanged(w, r, accountPath, user.Username, "saved")
		return
	}
	Redirect(w, r, accountPath, "saved")
}
