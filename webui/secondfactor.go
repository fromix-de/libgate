package webui

import (
	"context"
	"fmt"
	"html/template"
	"net/http"

	"github.com/fromix-de/libgate/qr"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/totp"
)

// accountPage is the data of the page of the own account.
type accountPage struct {
	// Secret and Code are shown while a second factor is being set up.
	Secret string
	Code   template.HTML
	// Recovery are new recovery codes, shown once; Left counts those that
	// have not been used.
	Recovery []string
	Left     int
	Error    string
}

const accountPath = "/account"

func (s *Server) handleAccount(w http.ResponseWriter, r *http.Request) {
	s.showAccount(w, r, http.StatusOK, accountPage{})
}

func (s *Server) showAccount(w http.ResponseWriter, r *http.Request, status int, data accountPage) {
	own, _ := r.Context().Value(sessionKey).(signedIn)
	if own.enrolment != "" && data.Recovery == nil {
		data.Secret = own.enrolment
		code, err := qr.Encode(totp.URI(s.Settings.CommonConfig().Product.Name+" "+s.Hostname, own.user.Username, own.enrolment))
		if err != nil {
			s.Logger.Warn("no QR code for the second factor", "error", err) // the page also shows the secret
		} else {
			data.Code = template.HTML(code.SVG(template.HTMLEscapeString(s.Renderer.Translator(r).T("factor.qr"))))
		}
	}
	if own.user.SecondFactor() {
		factor, err := s.Store.Q().SecondFactor(r.Context(), own.user.ID)
		if err != nil {
			s.ServerError(w, r, err)
			return
		}
		data.Left = len(factor.Recovery)
	}
	s.Renderer.Render(w, r, status, "account", "account.title", data)
}

// handleSecondFactor changes the second factor of the signed-in user. It is
// off until the user switches it on.
func (s *Server) handleSecondFactor(w http.ResponseWriter, r *http.Request) {
	own, _ := r.Context().Value(sessionKey).(signedIn)
	action := r.PathValue("action")
	if action != "confirm" && action != "cancel" {
		if err := s.Reauthenticate(r, r.PostFormValue("password")); err != nil {
			s.Fail(w, r, accountPath, err)
			return
		}
	}
	on := own.user.SecondFactor()
	switch {
	case action == "start" && !on:
		s.Auth.sessions.change(own.id, func(session *session) { session.enrolment = totp.NewSecret() })
		Redirect(w, r, accountPath, "")
	case action == "cancel":
		s.Auth.sessions.change(own.id, func(session *session) { session.enrolment = "" })
		Redirect(w, r, accountPath, "")
	case action == "confirm" && !on && own.enrolment != "":
		step, ok := totp.Match(own.enrolment, codeDigits(r.PostFormValue("code")), s.Now())
		if !ok {
			s.showAccount(w, r, http.StatusBadRequest, accountPage{Error: "flash.code_failed"})
			return
		}
		s.issueSecondFactor(w, r, own.user, own.enrolment, step, "account.second_factor.on")
	case action == "codes" && on:
		factor, err := s.Store.Q().SecondFactor(r.Context(), own.user.ID)
		if err != nil {
			s.Fail(w, r, accountPath, err)
			return
		}
		s.issueSecondFactor(w, r, own.user, factor.Secret, 0, "account.second_factor.codes")
	case action == "off" && on:
		if err := s.removeSecondFactor(r, own.user, "account.second_factor.off"); err != nil {
			s.Fail(w, r, accountPath, err)
			return
		}
		if err := s.Auth.renew(r); err != nil {
			s.Fail(w, r, accountPath, err)
			return
		}
		Redirect(w, r, accountPath, "saved")
	default:
		s.Fail(w, r, accountPath, ErrInvalidInput)
	}
}

// issueSecondFactor stores the second factor with new recovery codes and
// shows them once. step is the code that has just been used.
func (s *Server) issueSecondFactor(w http.ResponseWriter, r *http.Request, user store.User, secret string, step int64, action string) {
	codes, hashes := newRecoveryCodes()
	ctx := r.Context()
	err := Change(s, r, s.Store.InTx, action, func(ctx context.Context, q store.Queries) (string, error) {
		err := q.SetSecondFactor(ctx, user.ID, store.SecondFactor{Secret: secret, Created: s.Now(), Recovery: hashes})
		if err == nil && step > 0 {
			err = q.UseCodeStep(ctx, user.ID, step)
		}
		return user.Username, err
	})
	if err == nil {
		err = s.Auth.renew(r)
	}
	if err != nil {
		s.Fail(w, r, accountPath, err)
		return
	}
	if current, ok := s.Auth.current(r); ok {
		r = r.WithContext(context.WithValue(ctx, sessionKey, current))
	}
	s.showAccount(w, r, http.StatusOK, accountPage{Recovery: codes})
}

func (s *Server) removeSecondFactor(r *http.Request, user store.User, action string) error {
	return Change(s, r, s.Store.InTx, action, func(ctx context.Context, q store.Queries) (string, error) {
		return user.Username, q.DeleteSecondFactor(ctx, user.ID)
	})
}

// handleResetSecondFactor switches the second factor of another user off, for
// example after the loss of the phone.
func (s *Server) handleResetSecondFactor(w http.ResponseWriter, r *http.Request, id int64) {
	if err := s.Reauthenticate(r, r.PostFormValue("password")); err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	user, err := managedUser(r.Context(), s.Store.Q(), r, id)
	if err == nil {
		err = s.removeSecondFactor(r, user, "user.second_factor.reset")
	}
	if err != nil {
		s.Fail(w, r, usersPath, err)
		return
	}
	if id == CurrentUser(r).ID {
		if err := s.Auth.renew(r); err != nil {
			s.Fail(w, r, usersPath, err)
			return
		}
	}
	Redirect(w, r, usersPath, "saved")
}

// ReauthFields are the fields for browsers without script beside a button
// that needs the own password again: the password with the given name and,
// with a second factor, the one-time code. With script a dialog asks.
func (p Page) ReauthFields(name string) template.HTML {
	field := func(label, attributes string) string {
		return "<label>" + template.HTMLEscapeString(label) + " <input " + attributes + "></label>"
	}
	fields := field(p.L.T("reauth.password", p.User.Username),
		fmt.Sprintf(`type="password" name="%s" autocomplete="current-password"`, template.HTMLEscapeString(name)))
	if p.User.SecondFactor() {
		fields += field(p.L.T("reauth.code"), `type="text" name="`+codeField+`" autocomplete="one-time-code" spellcheck="false" class="code"`)
	}
	return template.HTML("<noscript>" + fields + "</noscript>")
}
