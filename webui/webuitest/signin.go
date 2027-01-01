package webuitest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
)

// Browsers signs users in to the web interface under test and keeps their
// sessions, one browser for each user. All users have the same password.
type Browsers struct {
	Handler  http.Handler
	Password string
	// Directory signs in with the directory service.
	Directory bool

	mu   sync.Mutex
	open map[string]session
}

type session struct {
	cookie *http.Cookie
	token  string
}

// Authorize adds the session of user to a request; "" leaves it anonymous.
func (b *Browsers) Authorize(r *http.Request, user string) {
	if user != "" {
		r.AddCookie(b.session(user).cookie)
	}
}

// Token returns the CSRF token of the session of user.
func (b *Browsers) Token(user string) string { return b.session(user).token }

// SignOut forgets the session of user, so that the next request signs in.
func (b *Browsers) SignOut(user string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.open, user)
}

func (b *Browsers) session(user string) session {
	b.mu.Lock()
	defer b.mu.Unlock()
	if found, ok := b.open[user]; ok {
		return found
	}
	signIn := SignIn
	if b.Directory {
		signIn = SignInDirectory
	}
	answer := signIn(b.Handler, user, b.Password)
	cookies := answer.Result().Cookies()
	if answer.Code != http.StatusSeeOther || len(cookies) != 1 {
		panic(fmt.Sprintf("sign-in of %s: %d", user, answer.Code))
	}
	page := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/account", nil)
	request.AddCookie(cookies[0])
	b.Handler.ServeHTTP(page, request)
	_, rest, _ := strings.Cut(page.Body.String(), `name="csrf_token" value="`)
	token, _, ok := strings.Cut(rest, `"`)
	if !ok {
		panic(fmt.Sprintf("no CSRF token for %s: %d", user, page.Code))
	}
	if b.open == nil {
		b.open = map[string]session{}
	}
	b.open[user] = session{cookies[0], token}
	return b.open[user]
}

// SignIn sends the form of the sign-in page for a local account.
func SignIn(handler http.Handler, user, password string) *httptest.ResponseRecorder {
	return Post(handler, "/login", url.Values{"username": {user}, "password": {password}})
}

// SignInDirectory sends the form for an account of the directory service.
func SignInDirectory(handler http.Handler, user, password string) *httptest.ResponseRecorder {
	return Post(handler, "/login", url.Values{"account": {"directory"}, "username": {user}, "password": {password}})
}

// Post sends a form with cookies.
func Post(handler http.Handler, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
