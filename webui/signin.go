package webui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/fromix-de/libgate/store"
)

const (
	signInPath  = "/login"
	codePath    = "/login/code"
	signOutPath = "/logout"

	directoryTestPath = "/settings/directory/test"
)

// Entries of the audit log for the sign-in.
const (
	actionSignIn     = "login"
	actionSignInFail = "login.failed"
	actionSignOut    = "logout"
)

// signInPage is the data of the sign-in page.
type signInPage struct {
	Next string
	// Code asks for the one-time code instead of name and password.
	Code bool
	// Choice offers the directory service next to the local accounts;
	// Directory is the selection.
	Choice, Directory bool
}

// openRoutes are the pages that work without a session.
func (s *Server) openRoutes(static http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r) // no list of the files
			return
		}
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /branding/logo", s.handleLogo)
	mux.HandleFunc("GET "+signInPath, s.handleSignInPage)
	mux.HandleFunc("POST "+signInPath, s.handleSignIn)
	mux.HandleFunc("POST "+codePath, s.handleSignInCode)
	return mux
}

// authenticate serves the open pages to everybody and all others only with a
// session. A browser is sent to the sign-in, programs get an error.
func (s *Server) authenticate(open *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := open.Handler(r); pattern != "" {
			open.ServeHTTP(w, r)
			return
		}
		current, ok := s.Auth.current(r)
		if ok && !current.pending {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, current)))
			return
		}
		if background(r) || !strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		target := signInPath
		if r.Method == http.MethodGet && r.URL.Path != "/" {
			target = WithParam(target, "next", localPath(r.URL.RequestURI()))
		}
		if _, err := r.Cookie(sessionCookie); err == nil && !ok {
			target = WithParam(target, "err", "session_ended")
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

func (s *Server) handleSignInPage(w http.ResponseWriter, r *http.Request) {
	next := SafeReturn(r.URL.Query().Get("next"), "/")
	current, ok := s.Auth.current(r)
	if ok && !current.pending {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	s.showSignIn(w, r, http.StatusOK, signInPage{Next: next, Code: ok}, "")
}

// showSignIn shows the sign-in with the message key, if any.
func (s *Server) showSignIn(w http.ResponseWriter, r *http.Request, status int, data signInPage, key string) {
	data.Choice = s.Settings.Common().Directory.Enabled
	s.Renderer.signIn(w, r, status, data, key)
}

// handleSignIn checks name and password.
func (s *Server) handleSignIn(w http.ResponseWriter, r *http.Request) {
	data := signInPage{Next: SafeReturn(r.PostFormValue("next"), "/"), Directory: r.PostFormValue("account") == "directory"}
	username := r.PostFormValue("username")
	user, err := s.Auth.checkPassword(r.Context(), username, r.PostFormValue("password"), attemptSource(s.remoteAddr(r)), data.Directory)
	if err != nil {
		s.signInFailed(w, r, username, data, err)
		return
	}
	s.Auth.start(w, r, user, user.SecondFactor())
	if user.SecondFactor() {
		http.Redirect(w, r, WithParam(signInPath, "next", data.Next), http.StatusSeeOther)
		return
	}
	s.signedIn(w, r, user, data.Next)
}

// handleSignInCode checks the one-time code after the password.
func (s *Server) handleSignInCode(w http.ResponseWriter, r *http.Request) {
	data := signInPage{Next: SafeReturn(r.PostFormValue("next"), "/"), Code: true}
	current, ok := s.Auth.current(r)
	if !ok || !current.pending {
		http.Redirect(w, r, WithParam(WithParam(signInPath, "next", data.Next), "err", "session_ended"), http.StatusSeeOther)
		return
	}
	if err := s.Auth.checkCode(r.Context(), current.user, r.PostFormValue("code")); err != nil {
		s.signInFailed(w, r, current.user.Username, data, err)
		return
	}
	// A new identifier: the one from before the code gives no access.
	s.Auth.start(w, r, current.user, false)
	s.signedIn(w, r, current.user, data.Next)
}

func (s *Server) signedIn(w http.ResponseWriter, r *http.Request, user store.User, next string) {
	details := ""
	if user.Directory {
		details = "directory"
	}
	s.auditSignIn(r, user.Username, actionSignIn, details)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// signInFailed records a refused sign-in and shows the page again. The audit
// log names known users only: a password typed into the wrong field must not
// stand there. Attempts during a wait are not recorded one by one, but those
// the browser has broken off are.
func (s *Server) signInFailed(w http.ResponseWriter, r *http.Request, username string, data signInPage, err error) {
	r = r.WithContext(context.WithoutCancel(r.Context()))
	status, key, reason := http.StatusUnauthorized, "sign_in_failed", "password"
	switch {
	case data.Code:
		key, reason = "code_failed", "code"
	case data.Directory:
		reason = "directory password"
	}
	switch {
	case errors.Is(err, errUnauthorized):
	case errors.Is(err, context.Canceled):
		reason += ", broken off"
	case errors.Is(err, errThrottled):
		status, key, reason = http.StatusTooManyRequests, "throttled", ""
	default:
		status, key, reason = http.StatusServiceUnavailable, strings.TrimPrefix(ReauthKey(err), "flash."), err.Error()
		s.Logger.Error("sign-in failed", "error", err)
	}
	if reason != "" {
		known, lookup := s.Store.Q().UserByName(r.Context(), strings.ToLower(strings.TrimSpace(username)))
		if lookup != nil {
			known.Username = "?"
		}
		s.auditSignIn(r, known.Username, actionSignInFail, reason)
		s.Logger.Warn("login failed", "username", known.Username, "remote", s.remoteAddr(r))
	}
	s.showSignIn(w, r, status, data, "flash."+key)
}

func (s *Server) auditSignIn(r *http.Request, username, action, details string) {
	if err := s.Store.Q().AddAudit(r.Context(), store.AuditEntry{Time: s.Now(), Username: username, RemoteAddr: s.remoteAddr(r),
		Action: action, Details: details}); err != nil {
		s.Logger.Error("audit failed", "error", err)
	}
}

func (s *Server) handleSignOut(w http.ResponseWriter, r *http.Request) {
	s.auditSignIn(r, CurrentUser(r).Username, actionSignOut, "")
	s.Auth.finish(w, r)
	http.Redirect(w, r, signInPath+"?"+url.Values{"ok": {"signed_out"}}.Encode(), http.StatusSeeOther)
}
