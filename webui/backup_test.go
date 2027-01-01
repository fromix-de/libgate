package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// closedBrowser takes no part of the answer.
type closedBrowser struct{ *httptest.ResponseRecorder }

func (closedBrowser) Write([]byte) (int, error) { return 0, http.ErrHandlerTimeout }

// A download that the browser breaks off is in the audit log all the same.
func TestBrokenOffDownloadIsAudited(t *testing.T) {
	env := newTestEnv(t)
	request := httptest.NewRequest("POST", "/settings/backup", nil)
	env.browsers.Authorize(request, "admin")
	func() {
		defer func() {
			if got := recover(); got != http.ErrAbortHandler {
				t.Errorf("recovered %v", got)
			}
		}()
		env.server.handleBackup(closedBrowser{httptest.NewRecorder()}, request)
	}()
	if got := env.audited(t, "backup.download"); len(got) != 1 {
		t.Errorf("entries = %v", got)
	}
}

// So is an attempt to sign in.
func TestBrokenOffSignInIsAudited(t *testing.T) {
	env := newTestEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	form := url.Values{"username": {"admin"}, "password": {"wrong"}}
	request := httptest.NewRequestWithContext(ctx, "POST", signInPath, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	env.server.handleSignIn(httptest.NewRecorder(), request)
	if got := env.audited(t, actionSignInFail); len(got) != 1 || got[0].Username != "admin" || !strings.Contains(got[0].Details, "broken off") {
		t.Errorf("entries = %v", got)
	}
}
