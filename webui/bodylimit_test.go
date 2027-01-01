package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestModuleBodyLimit: an upload path of a module gets the limit of its
// route, every other path keeps the general limit.
func TestModuleBodyLimit(t *testing.T) {
	handler := limitBody(10, 20, []string{"/import"}, map[string]int64{"/modules/system/updates/upload": 100},
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.ReadAll(r.Body); err != nil {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			}
		}))
	for _, c := range []struct {
		path string
		size int
		ok   bool
	}{
		{"/modules/system/updates/upload", 100, true},
		{"/modules/system/updates/upload", 101, false},
		{"/import", 20, true},
		{"/import", 21, false},
		{"/settings", 10, true},
		{"/settings", 50, false},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(strings.Repeat("x", c.size))))
		if (w.Code == http.StatusOK) != c.ok {
			t.Errorf("%s with %d bytes: %d", c.path, c.size, w.Code)
		}
	}
}
