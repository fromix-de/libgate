package webui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/totp"
	"github.com/fromix-de/libgate/webui/webuitest"
)

// clock lets a test move the time of the sign-in and the pages.
func (e *testEnv) clock() func(time.Duration) {
	offset := time.Duration(0)
	now := func() time.Time { return time.Now().Add(offset) }
	e.server.now, e.server.Auth.now = now, now
	return func(d time.Duration) { offset += d }
}

func (e *testEnv) user(t *testing.T, name string) store.User {
	t.Helper()
	user, err := e.server.Store.Q().UserByName(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func (e *testEnv) audited(t *testing.T, action string) []store.AuditEntry {
	t.Helper()
	entries, err := e.server.Store.Q().ListAudit(context.Background(), store.AuditFilter{}, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	var found []store.AuditEntry
	for _, entry := range entries {
		if entry.Action == action {
			found = append(found, entry)
		}
	}
	return found
}

func TestSignInAndOut(t *testing.T) {
	env := newTestEnv(t)
	request := httptest.NewRequest(http.MethodGet, "/users?x=1", nil)
	request.Header.Set("Accept", "text/html")
	answer := httptest.NewRecorder()
	env.handler.ServeHTTP(answer, request)
	if location := answer.Header().Get("Location"); answer.Code != http.StatusSeeOther || location != "/login?next=%2Fusers%3Fx%3D1" {
		t.Fatalf("anonymous browser: %d %q", answer.Code, location)
	}
	for _, path := range []string{"/login", "/static/app.css"} {
		if r := env.do(t, "GET", path, "", nil); r.Code != http.StatusOK {
			t.Errorf("%s: %d", path, r.Code)
		}
	}
	for _, path := range []string{"/static/", "/login/code", "/hello", "/logout"} {
		if r := env.do(t, "GET", path, "", nil); r.Code == http.StatusOK {
			t.Errorf("%s is open", path)
		}
	}
	if page := env.do(t, "GET", "/login", "", nil).Body.String(); strings.Contains(page, "/account") || !strings.Contains(page, "testGate") {
		t.Error("wrong sign-in page")
	}

	answer = webuitest.Post(env.handler, "/login", url.Values{"username": {" Admin "}, "password": {testPassword}, "next": {"/users?x=1"}})
	cookies := answer.Result().Cookies()
	if answer.Code != http.StatusSeeOther || answer.Header().Get("Location") != "/users?x=1" || len(cookies) != 1 {
		t.Fatalf("sign-in: %d %v", answer.Code, answer.Header())
	}
	cookie := cookies[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Domain != "" ||
		cookie.MaxAge != 0 || !strings.HasPrefix(cookie.Name, "__Host-") {
		t.Errorf("cookie %+v", cookie)
	}
	if r := webuitest.Post(env.handler, "/login", url.Values{"username": {"admin"}, "password": {testPassword}, "next": {"//evil.example"}}); r.Header().Get("Location") != "/" {
		t.Errorf("next: %q", r.Header().Get("Location"))
	}
	get := func() int { return env.do(t, "GET", "/users", "", nil, cookie.Name+"="+cookie.Value).Code }
	if get() != http.StatusOK {
		t.Fatal("session refused")
	}
	token := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).
		FindStringSubmatch(env.do(t, "GET", "/account", "", nil, cookie.Name+"="+cookie.Value).Body.String())[1]
	for _, wrong := range []string{"", "wrong", env.browsers.Token("viewer")} {
		if r := webuitest.Post(env.handler, "/logout", url.Values{CSRFField: {wrong}}, cookie); r.Code != http.StatusForbidden {
			t.Fatalf("token %q: %d", wrong, r.Code)
		}
	}
	r := webuitest.Post(env.handler, "/logout", url.Values{CSRFField: {token}}, cookie)
	if r.Code != http.StatusSeeOther || r.Result().Cookies()[0].MaxAge >= 0 || get() != http.StatusUnauthorized {
		t.Fatalf("sign-out: %d", r.Code)
	}
	if len(env.audited(t, actionSignIn)) != 3 || len(env.audited(t, actionSignOut)) != 1 {
		t.Error("sign-in or sign-out not recorded")
	}
}

func TestSignInRefused(t *testing.T) {
	env := newTestEnv(t)
	move := env.clock()
	for i, c := range []struct{ user, recorded string }{{"admin", "admin"}, {"my secret password", "?"}} {
		r := webuitest.SignIn(env.handler, c.user, "wrong password!")
		if r.Code != http.StatusUnauthorized || len(r.Result().Cookies()) != 0 || !strings.Contains(r.Body.String(), `role="alert"`) {
			t.Fatalf("%s: %d", c.user, r.Code)
		}
		if entries := env.audited(t, actionSignInFail); len(entries) != i+1 || entries[0].Username != c.recorded || strings.Contains(entries[0].Details, "secret") {
			t.Fatalf("%s: audit %+v", c.user, entries)
		}
	}
	for range 4 {
		webuitest.SignIn(env.handler, "admin", "wrong password!")
	}
	if r := webuitest.SignIn(env.handler, "admin", testPassword); r.Code != http.StatusTooManyRequests {
		t.Fatalf("not throttled: %d", r.Code)
	}
	if r := webuitest.SignIn(env.handler, "viewer", testPassword); r.Code != http.StatusSeeOther {
		t.Fatalf("another user has to wait: %d", r.Code)
	}
	move(time.Minute)
	if r := webuitest.SignIn(env.handler, "admin", testPassword); r.Code != http.StatusSeeOther {
		t.Fatalf("after the wait: %d", r.Code)
	}
}

// TestSignInFromOneNetwork: a host can use every address of its /64.
func TestSignInFromOneNetwork(t *testing.T) {
	env := newTestEnv(t)
	signIn := func(address, password string) int {
		request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"username": {"admin"}, "password": {password}}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.RemoteAddr = "[" + address + "]:50000"
		answer := httptest.NewRecorder()
		env.handler.ServeHTTP(answer, request)
		return answer.Code
	}
	for i := range 6 {
		signIn(fmt.Sprintf("2001:db8:1:2::%x", i+1), "wrong password!")
	}
	if code := signIn("2001:db8:1:2:ffff::1", testPassword); code != http.StatusTooManyRequests {
		t.Errorf("another address of the same network: %d", code)
	}
	if code := signIn("2001:db8:1:3::1", testPassword); code != http.StatusSeeOther {
		t.Errorf("another network: %d", code)
	}
	if code := signIn("2001:db8:1:4::1", strings.Repeat("x", 100)); code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", code)
	}
}

func TestSessionEnds(t *testing.T) {
	ctx := context.Background()
	hash, err := HashPassword("another password", 10)
	if err != nil {
		t.Fatal(err)
	}
	for name, end := range map[string]func(*testEnv, func(time.Duration)) error{
		"idle": func(_ *testEnv, move func(time.Duration)) error { move(16 * time.Minute); return nil },
		"password": func(e *testEnv, _ func(time.Duration)) error {
			return e.server.Store.Q().SetUserPassword(ctx, e.user(t, "viewer").ID, hash)
		},
		"role": func(e *testEnv, _ func(time.Duration)) error {
			return e.server.Store.Q().SetUserRoles(ctx, e.user(t, "viewer").ID, store.RolesOf(store.RoleAdmin))
		},
		"deleted": func(e *testEnv, _ func(time.Duration)) error {
			return e.server.Store.Q().DeleteUser(ctx, e.user(t, "viewer").ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t)
			move := env.clock()
			if r := env.do(t, "GET", "/hello", "viewer", nil); r.Code != http.StatusOK {
				t.Fatal(r.Code)
			}
			if err := end(env, move); err != nil {
				t.Fatal(err)
			}
			if r := env.do(t, "GET", "/hello", "viewer", nil); r.Code != http.StatusUnauthorized {
				t.Fatalf("still signed in: %d", r.Code)
			}
		})
	}
}

// TestSessionLimits: requests of the user keep a session alive, those a page
// sends by itself do not, and no session lasts longer than the limit.
func TestSessionLimits(t *testing.T) {
	env := newTestEnv(t)
	move := env.clock()
	get := func(header, value string) int {
		request := httptest.NewRequest(http.MethodGet, "/hello", nil)
		request.Header.Set(header, value)
		env.browsers.Authorize(request, "viewer")
		recorder := httptest.NewRecorder()
		env.handler.ServeHTTP(recorder, request)
		return recorder.Code
	}
	for i := range 47 { // 7 h 50 min
		if get("Accept", "text/html") != http.StatusOK {
			t.Fatalf("ended after %d requests", i)
		}
		move(10 * time.Minute)
	}
	move(11 * time.Minute)
	if get("X", "") != http.StatusUnauthorized {
		t.Fatal("longer than the limit")
	}
	env.browsers.SignOut("viewer")
	for _, c := range [][2]string{{backgroundHeader, "1"}, {"Accept", "text/event-stream"}} {
		if get("X", "") != http.StatusOK {
			t.Fatal("not signed in")
		}
		move(10 * time.Minute)
		if get(c[0], c[1]) != http.StatusOK {
			t.Fatal("ended too early")
		}
		move(10 * time.Minute)
		if get(c[0], c[1]) != http.StatusUnauthorized {
			t.Fatalf("%s keeps the session alive", c[0])
		}
		env.browsers.SignOut("viewer")
	}
}

func TestSessionsPerUser(t *testing.T) {
	env := newTestEnv(t)
	user, now := env.user(t, "admin"), time.Now()
	list := &env.server.Auth.sessions
	first := list.open(user, false, now)
	for i := range maxSessions {
		list.open(user, false, now.Add(time.Duration(i+1)*time.Second))
	}
	if _, ok := list.get(first, time.Hour, time.Hour, now); ok || len(list.list) != maxSessions {
		t.Fatalf("%d sessions", len(list.list))
	}
}

// enrol switches the second factor of a user on and returns the secret and
// the recovery codes.
func (e *testEnv) enrol(t *testing.T, user string) (string, []string) {
	t.Helper()
	post := func(action string, form url.Values) *httptest.ResponseRecorder {
		form.Set(CSRFField, e.browsers.Token(user))
		return e.do(t, http.MethodPost, "/account/second-factor/"+action, user, form)
	}
	if r := post("start", url.Values{"password": {"wrong password!"}}); !strings.Contains(r.Header().Get("Location"), "err=bad_password") {
		t.Fatalf("start without the password: %s", r.Header().Get("Location"))
	}
	post("start", url.Values{"password": {testPassword}})
	page := e.do(t, "GET", "/account", user, nil).Body.String()
	match := regexp.MustCompile(`<span class="mono">([A-Z2-7]{32})</span>`).FindStringSubmatch(page)
	if match == nil || !strings.Contains(page, `class="qr"`) {
		t.Fatal("no secret or QR code on the page")
	}
	if r := post("confirm", url.Values{"code": {"000"}}); r.Code != http.StatusBadRequest || e.user(t, user).SecondFactor() {
		t.Fatalf("wrong first code: %d", r.Code)
	}
	r := post("confirm", url.Values{"code": {code(t, match[1], e.server.Now())}})
	codes := regexp.MustCompile(`<li>([A-Z2-7-]{19})</li>`).FindAllStringSubmatch(r.Body.String(), -1)
	if r.Code != http.StatusOK || len(codes) != recoveryCodes || !e.user(t, user).SecondFactor() {
		t.Fatalf("not switched on: %d, %d codes", r.Code, len(codes))
	}
	// The session goes on, and the codes are shown once only.
	page = e.do(t, "GET", "/account", user, nil).Body.String()
	var recovery []string
	for _, c := range codes {
		recovery = append(recovery, c[1])
		if strings.Contains(page, c[1]) {
			t.Fatal("recovery codes shown again")
		}
	}
	if strings.Contains(page, match[1]) {
		t.Fatal("secret shown again")
	}
	return match[1], recovery
}

func code(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	value, err := totp.Code(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestSecondFactor(t *testing.T) {
	env := newTestEnv(t)
	move := env.clock()
	secret, recovery := env.enrol(t, "viewer")

	password := func() *http.Cookie {
		t.Helper()
		r := webuitest.SignIn(env.handler, "viewer", testPassword)
		if r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Header().Get("Location"), "/login") {
			t.Fatalf("password: %d %s", r.Code, r.Header().Get("Location"))
		}
		return r.Result().Cookies()[0]
	}
	enter := func(cookie *http.Cookie, code string) *httptest.ResponseRecorder {
		return webuitest.Post(env.handler, "/login/code", url.Values{"code": {code}, "next": {"/hello"}}, cookie)
	}
	hello := func(cookie *http.Cookie) int {
		return env.do(t, "GET", "/hello", "", nil, cookie.Name+"="+cookie.Value).Code
	}

	pending := password()
	if hello(pending) != http.StatusUnauthorized {
		t.Fatal("signed in without the code")
	}
	// The code of the enrolment is used up.
	if r := enter(pending, code(t, secret, env.server.Now())); r.Code != http.StatusUnauthorized {
		t.Fatalf("used code: %d", r.Code)
	}
	move(time.Minute)
	pending = password()
	r := enter(pending, code(t, secret, env.server.Now()))
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/hello" {
		t.Fatalf("code: %d", r.Code)
	}
	full := r.Result().Cookies()[0]
	if hello(full) != http.StatusOK || full.Value == pending.Value || hello(pending) != http.StatusUnauthorized {
		t.Fatal("wrong sessions after the code")
	}
	// A recovery code works once, in any notation.
	if r := enter(password(), strings.ToLower(strings.ReplaceAll(recovery[0], "-", " "))); r.Code != http.StatusSeeOther {
		t.Fatalf("recovery code: %d", r.Code)
	}
	if r := enter(password(), recovery[0]); r.Code != http.StatusUnauthorized {
		t.Fatalf("recovery code used twice: %d", r.Code)
	}
	// Guessing has to wait; a recovery code still helps.
	pending = password()
	for range 6 {
		enter(pending, "000000")
	}
	move(30 * time.Second)
	if r := enter(pending, code(t, secret, env.server.Now())); r.Code != http.StatusTooManyRequests {
		t.Fatalf("guessing: %d", r.Code)
	}
	if r := enter(pending, recovery[1]); r.Code != http.StatusSeeOther {
		t.Fatalf("recovery code while waiting: %d", r.Code)
	}
	// The time for the code is short.
	pending = password()
	move(6 * time.Minute)
	if r := enter(pending, code(t, secret, env.server.Now())); !strings.Contains(r.Header().Get("Location"), "session_ended") {
		t.Fatalf("late code: %d", r.Code)
	}
	if len(env.audited(t, "account.second_factor.on")) != 1 || len(env.audited(t, "account.recovery_code")) != 2 {
		t.Error("not recorded")
	}
}

func TestSecondFactorReauthentication(t *testing.T) {
	env := newTestEnv(t)
	move := env.clock()
	secret, _ := env.enrol(t, "admin")
	move(time.Minute)
	off := func(oneTime string) string {
		return env.post(t, "/account/second-factor/off", url.Values{"password": {testPassword}, codeField: {oneTime}}).Header().Get("Location")
	}
	if location := off(""); !strings.Contains(location, "err=bad_password") {
		t.Fatalf("without code: %s", location)
	}
	if page := env.do(t, "GET", "/account", "admin", nil).Body.String(); !strings.Contains(page, `name="reauth_code"`) {
		t.Error("the dialog does not ask for the code")
	}
	if location := off(code(t, secret, env.server.Now())); !strings.Contains(location, "ok=saved") || env.user(t, "admin").SecondFactor() {
		t.Fatalf("with code: %s", location)
	}
	if r := env.do(t, "GET", "/account", "admin", nil); r.Code != http.StatusOK || strings.Contains(r.Body.String(), `name="reauth_code"`) {
		t.Fatalf("after switching off: %d", r.Code)
	}
}

func TestResetSecondFactor(t *testing.T) {
	env := newTestEnv(t)
	env.enrol(t, "viewer")
	path := "/users/" + strconv.FormatInt(env.user(t, "viewer").ID, 10) + "/second-factor/reset"
	if r := env.do(t, http.MethodPost, path, "viewer", url.Values{CSRFField: {env.browsers.Token("viewer")}, "password": {testPassword}}); r.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", r.Code)
	}
	if location := env.post(t, path, url.Values{"password": {"no"}}).Header().Get("Location"); !strings.Contains(location, "bad_password") {
		t.Fatal(location)
	}
	if location := env.post(t, path, url.Values{"password": {testPassword}}).Header().Get("Location"); !strings.Contains(location, "ok=saved") {
		t.Fatal(location)
	}
	if env.user(t, "viewer").SecondFactor() || env.do(t, "GET", "/hello", "viewer", nil).Code != http.StatusUnauthorized {
		t.Fatal("factor or session still there")
	}
}

// TestOwnPasswordKeepsSession: a changed password ends all other sessions.
func TestOwnPasswordKeepsSession(t *testing.T) {
	env := newTestEnv(t)
	other := webuitest.SignIn(env.handler, "admin", testPassword).Result().Cookies()[0]
	r := env.post(t, "/account", url.Values{"current_password": {testPassword}, "new_password": {"a much longer password"}})
	if !strings.Contains(r.Header().Get("Location"), "ok=saved") {
		t.Fatal(r.Header().Get("Location"))
	}
	if env.do(t, "GET", "/account", "admin", nil).Code != http.StatusOK {
		t.Error("own session ended")
	}
	if env.do(t, "GET", "/account", "", nil, other.Name+"="+other.Value).Code != http.StatusUnauthorized {
		t.Error("other session goes on")
	}
}
