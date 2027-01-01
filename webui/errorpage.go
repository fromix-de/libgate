package webui

import (
	"net/http"
	"strings"
)

// errorTitles are the title keys of the refusals shown as a page.
var errorTitles = map[int]string{
	http.StatusForbidden:           "error.forbidden",
	http.StatusNotFound:            "error.not_found",
	http.StatusInternalServerError: "error.internal",
	http.StatusLocked:              "error.passive",
}

// errorPages shows plain text refusals, such as those of http.NotFound, as a
// page with title, language and navigation when a browser asks for a page.
// Scripts and other programs keep the plain text.
func (s *Server) errorPages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept"), "text/html") {
			next.ServeHTTP(w, r)
			return
		}
		held := &errorWriter{ResponseWriter: w}
		next.ServeHTTP(held, r)
		if held.status != 0 {
			w.Header().Del("Content-Length")
			s.Renderer.Render(w, r, held.status, "error", errorTitles[held.status], errorTitles[held.status]+"_text")
		}
	})
}

// errorWriter holds back a plain text refusal; status is 0 for all others.
type errorWriter struct {
	http.ResponseWriter
	status  int
	started bool
}

func (w *errorWriter) WriteHeader(status int) {
	if !w.started && errorTitles[status] != "" && strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		w.status = status
	}
	w.started = true
	if w.status == 0 {
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *errorWriter) Write(content []byte) (int, error) {
	w.started = true
	if w.status != 0 {
		return len(content), nil
	}
	return w.ResponseWriter.Write(content)
}

// Unwrap gives http.ResponseController access to flushing and deadlines.
func (w *errorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
