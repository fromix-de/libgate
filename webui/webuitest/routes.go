package webuitest

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var openForm = regexp.MustCompile(`mux\.HandleFunc\("POST ([^"]+)"`)

// OnlyOpenForms checks that the routes in a source file accept forms without
// asking for a right only at the given paths.
func OnlyOpenForms(t *testing.T, file string, allowed ...string) {
	t.Helper()
	source, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range openForm.FindAllSubmatch(source, -1) {
		if path := string(match[1]); !slices.Contains(allowed, path) {
			t.Errorf("%s: every user can send POST %s", file, path)
		}
	}
}

// CheckAccess sends every request ("GET /path", "POST /path") as every user
// and checks that only the users listed for it are not refused.
func (b *Browsers) CheckAccess(t *testing.T, users []string, requests map[string]string) {
	t.Helper()
	for request, allowed := range requests {
		method, path, _ := strings.Cut(request, " ")
		for _, user := range users {
			var form url.Values
			if method == http.MethodPost {
				form = url.Values{"csrf_token": {b.Token(user)}}
			}
			r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
			if form != nil {
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			b.Authorize(r, user)
			answer := httptest.NewRecorder()
			b.Handler.ServeHTTP(answer, r)
			if got := answer.Code != http.StatusForbidden; got != slices.Contains(strings.Fields(allowed), user) {
				t.Errorf("%s as %s: %d", request, user, answer.Code)
			}
		}
	}
}
