package webui

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/directory"
	"github.com/fromix-de/libgate/directory/directorytest"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui/webuitest"
)

const testGroups = ",OU=Groups,DC=example,DC=org"

// withDirectory saves the form of the directory service and activates it.
func (e *testEnv) withDirectory(t *testing.T) *directorytest.Server {
	t.Helper()
	server := directorytest.Start(t)
	form := url.Values{"enabled": {"1"}, "kind": {directory.KindAD}, "servers": {server.Address}, "domain": {"Example.org"},
		"admin_group": {"CN=admins" + testGroups}, "viewer_group": {"CN=viewers" + testGroups}, "ca": {strings.ReplaceAll(server.CA, "\n", "\r\n")}}
	if r := e.post(t, "/settings/directory", form); !strings.Contains(r.Header().Get("Location"), "ok=saved") {
		t.Fatalf("not saved: %d %s", r.Code, r.Body)
	}
	if page := e.do(t, "GET", "/settings?tab=directory", "admin", nil).Body.String(); !strings.Contains(page, "Test CA") || !strings.Contains(page, "test_password") {
		t.Fatal("wrong page of the directory service")
	}
	return server
}

func directoryUser(name string, groups ...string) directorytest.User {
	user := directorytest.User{Password: "directory password", Account: name, DN: "CN=" + name + ",DC=example,DC=org"}
	for _, group := range groups {
		user.Groups = append(user.Groups, "CN="+group+testGroups)
	}
	return user
}

func TestDirectorySignIn(t *testing.T) {
	env := newTestEnv(t)
	server := env.withDirectory(t)
	server.Set("alice@example.org", directoryUser("alice", "viewers"))
	server.Set("admin@example.org", directoryUser("admin", "admins"))
	server.Set("other@example.org", directoryUser("admin", "admins"))
	server.Set("carol@example.org", directoryUser("carol"))
	signIn := func(name string) int { return webuitest.SignInDirectory(env.handler, name, "directory password").Code }

	if signIn("alice") != http.StatusSeeOther {
		t.Fatal("refused")
	}
	user := env.user(t, "alice")
	if !user.Directory || user.PasswordHash != "" || user.Roles != store.RolesOf(store.RoleViewer) {
		t.Fatalf("%+v", user)
	}
	// Neither the name nor another name of the account takes over a local user.
	if signIn("admin") != http.StatusUnauthorized || signIn("other") != http.StatusUnauthorized || env.user(t, "admin").Directory {
		t.Fatal("local user taken over")
	}
	if signIn("carol") != http.StatusUnauthorized {
		t.Fatal("user without a group")
	}
	// Another group is another role and ends the session.
	env.browsers.Password, env.browsers.Directory = "directory password", true
	if env.do(t, "GET", "/hello", "alice", nil).Code != http.StatusOK {
		t.Fatal("no session")
	}
	server.Set("alice@example.org", directoryUser("alice", "admins"))
	if signIn("alice") != http.StatusSeeOther || env.user(t, "alice").Roles != store.RolesOf(store.RoleAdmin) {
		t.Fatal("role not changed")
	}
	if env.do(t, "GET", "/hello", "alice", nil).Code != http.StatusUnauthorized {
		t.Fatal("session with the old role")
	}
	if created := env.audited(t, "user.create"); len(created) != 1 || created[0].Username != directoryAuditor {
		t.Errorf("audit %+v", created)
	}
	// The web interface neither changes role nor password.
	env.browsers.Password, env.browsers.Directory = testPassword, false
	path := "/users/" + strconv.FormatInt(user.ID, 10)
	if location := env.post(t, path, url.Values{"role": {"viewer"}, "password": {"a long new password"}}).Header().Get("Location"); !strings.Contains(location, "err=invalid_input") {
		t.Error(location)
	}
	// A local administrator has to stay, whatever the directory says.
	id := env.user(t, "admin").ID
	if location := env.post(t, "/users/"+strconv.FormatInt(id, 10), url.Values{"role": {"viewer"}}).Header().Get("Location"); !strings.Contains(location, "err=last_admin") {
		t.Error(location)
	}
	env.browsers.Password, env.browsers.Directory = "directory password", true
	env.browsers.SignOut("alice")
	env.do(t, "GET", "/hello", "alice", nil)
	values := env.server.Settings.Common()
	values.Directory.Enabled = false
	if err := env.server.Settings.SaveCommon(values, nil); err != nil {
		t.Fatal(err)
	}
	if env.do(t, "GET", "/hello", "alice", nil).Code != http.StatusUnauthorized || signIn("alice") != http.StatusUnauthorized {
		t.Error("access without the directory service")
	}
}

// TestSignInChoice: the page offers the directory service only when it is set
// up, and neither kind of account stands in for the other.
func TestSignInChoice(t *testing.T) {
	env := newTestEnv(t)
	page := func() string { return env.do(t, "GET", "/login", "", nil).Body.String() }
	if strings.Contains(page(), `name="account"`) {
		t.Fatal("choice without a directory service")
	}
	if webuitest.SignInDirectory(env.handler, "admin", testPassword).Code != http.StatusUnauthorized {
		t.Fatal("directory service not set up, but accepted")
	}
	server := env.withDirectory(t)
	server.Set("alice@example.org", directoryUser("alice", "viewers"))
	if !strings.Contains(page(), `value="local" checked`) {
		t.Fatal("no choice, or the local account is not preselected")
	}
	if webuitest.SignIn(env.handler, "alice", "directory password").Code != http.StatusUnauthorized {
		t.Fatal("user of the directory accepted as a local account")
	}
	r := webuitest.SignInDirectory(env.handler, "admin", testPassword)
	if r.Code != http.StatusUnauthorized || !strings.Contains(r.Body.String(), `value="directory" checked`) {
		t.Fatalf("local user in the directory: %d, or the choice is lost", r.Code)
	}
	if webuitest.SignInDirectory(env.handler, "alice", "directory password").Code != http.StatusSeeOther {
		t.Fatal("refused")
	}
	if webuitest.SignIn(env.handler, "alice", "directory password").Code != http.StatusUnauthorized {
		t.Fatal("known user of the directory accepted as a local account")
	}
}

// TestDirectoryUnavailable: local users sign in, the others learn why not.
func TestDirectoryUnavailable(t *testing.T) {
	env := newTestEnv(t)
	env.withDirectory(t)
	values := env.server.Settings.Common()
	values.Directory.Servers = []string{"127.0.0.1:1"}
	if err := env.server.Settings.SaveCommon(values, nil); err != nil {
		t.Fatal(err)
	}
	// Without an answer no attempt counts as a wrong password.
	for i := range 8 {
		if r := webuitest.SignInDirectory(env.handler, "alice", "directory password"); r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "unavailable") {
			t.Fatalf("attempt %d: %d", i, r.Code)
		}
	}
	form := url.Values{"username": {"alice"}, "password": {"directory password"}}
	if r := env.post(t, "/settings/directory/test", form); r.Code != http.StatusBadGateway || !strings.Contains(r.Body.String(), "The check failed: ") {
		t.Fatalf("%d", r.Code)
	}
	if webuitest.SignIn(env.handler, "admin", testPassword).Code != http.StatusSeeOther {
		t.Fatal("local user refused")
	}
}

func TestDirectoryTest(t *testing.T) {
	env := newTestEnv(t)
	server := env.withDirectory(t)
	server.Set("alice@example.org", directoryUser("alice", "admins"))
	try := func(password string) (int, string) {
		r := env.post(t, "/settings/directory/test", url.Values{"username": {"alice"}, "password": {password}})
		return r.Code, r.Body.String()
	}
	if code, body := try("directory password"); code != http.StatusOK || !strings.Contains(body, "alice can sign in, role: Administrator") {
		t.Fatalf("%d", code)
	}
	if code, body := try("wrong"); code == http.StatusOK || !strings.Contains(body, "refuses") {
		t.Fatalf("%d", code)
	}
	if _, err := env.server.Store.Q().UserByName(t.Context(), "alice"); err == nil {
		t.Fatal("the test created a user")
	}
	if len(env.audited(t, "settings.directory_test")) != 2 {
		t.Error("not recorded")
	}
}

// TestPassiveNode: what the pair shares changes on the active node only.
func TestPassiveNode(t *testing.T) {
	env := newTestEnv(t)
	server := env.withDirectory(t)
	server.Set("alice@example.org", directoryUser("alice", "viewers"))
	secret, recovery := env.enrol(t, "admin")
	env.server.Auth.pair = func() *pairstate.Status { return &pairstate.Status{Paired: true, Shared: []string{"users"}} }
	if r := webuitest.SignInDirectory(env.handler, "alice", "directory password"); r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "active node") {
		t.Fatalf("first sign-in: %d", r.Code)
	}
	pending := webuitest.SignIn(env.handler, "admin", testPassword).Result().Cookies()[0]
	if r := webuitest.Post(env.handler, "/login/code", url.Values{"code": {recovery[0]}}, pending); !strings.Contains(r.Body.String(), "active node") {
		t.Fatalf("recovery code: %d", r.Code)
	}
	env.clock()(time.Minute)
	if r := webuitest.Post(env.handler, "/login/code", url.Values{"code": {code(t, secret, env.server.Now())}}, pending); r.Code != http.StatusSeeOther {
		t.Fatalf("one-time code: %d", r.Code)
	}
}
