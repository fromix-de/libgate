package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A browser gets a refusal as a page with title and language, a script the
// plain text; both keep the status.
func TestRefusalsArePages(t *testing.T) {
	env := newTestEnv(t)
	for _, c := range []struct {
		accept, path string
		status       int
		page         bool
	}{
		{"text/html,application/xhtml+xml", "/unknown", http.StatusNotFound, true},
		{"*/*", "/unknown", http.StatusNotFound, false},
		{"text/html", "/account", http.StatusOK, true},
	} {
		request := httptest.NewRequest(http.MethodGet, c.path, nil)
		request.Header.Set("Accept", c.accept)
		env.browsers.Authorize(request, "admin")
		response := httptest.NewRecorder()
		env.handler.ServeHTTP(response, request)
		body := response.Body.String()
		if response.Code != c.status {
			t.Errorf("%s %s: status %d", c.accept, c.path, response.Code)
		}
		if got := strings.Contains(body, "<html lang=") && strings.Contains(body, "<title>"); got != c.page {
			t.Errorf("%s %s: page %v, want %v", c.accept, c.path, got, c.page)
		}
	}
}

// The writer passes everything but plain text refusals on unchanged.
func TestErrorWriterPassesOthers(t *testing.T) {
	recorder := httptest.NewRecorder()
	w := &errorWriter{ResponseWriter: recorder}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	if _, err := w.Write([]byte("{}")); err != nil {
		t.Fatal(err)
	}
	if w.status != 0 || recorder.Code != http.StatusNotFound || recorder.Body.String() != "{}" {
		t.Errorf("held %d, passed %d %q", w.status, recorder.Code, recorder.Body.String())
	}
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Errorf("flush: %v", err)
	}
}
