package webui

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/fromix-de/libgate/store"
)

type contextKey int

const sessionKey contextKey = iota // signedIn

// contentSecurityPolicy allows only same-origin scripts, styles and images
// and no inline code.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Frame-Options", "DENY")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Cross-Origin-Opener-Policy", "same-origin")
		header.Set("Cross-Origin-Resource-Policy", "same-origin")
		header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		header.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// limitBody caps request bodies; the upload paths get their own limit,
// paths of modules the limit their route declares.
func limitBody(limit, importLimit int64, uploads []string, modules map[string]int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if max, ok := modules[r.URL.Path]; ok {
			r.Body = http.MaxBytesReader(w, r.Body, max)
		} else if slices.Contains(uploads, r.URL.Path) {
			r.Body = http.MaxBytesReader(w, r.Body, importLimit)
		} else {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

// checkCSRF rejects state-changing requests without a valid token.
func (s *Server) checkCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		token := r.Header.Get(csrfHeader)
		if token == "" {
			token = r.PostFormValue(CSRFField)
		}
		if current, _ := r.Context().Value(sessionKey).(signedIn); !current.csrfValid(token) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// guarded is a handler for users with a right. The draft asks it for the
// right before it stores, shows or carries out a form of the path.
type guarded struct {
	right func(path string) store.Right
	next  http.HandlerFunc
}

// ServeHTTP rejects users without the right.
func (g guarded) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !CurrentUser(r).May(g.right(r.URL.Path)) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	g.next(w, r)
}

// Require returns a handler that rejects users without a right. Every route
// that changes something has one.
func Require(right store.Right, next http.HandlerFunc) http.Handler {
	return guarded{func(string) store.Right { return right }, next}
}

// tabRight returns the right to save a tab of the settings.
func (s *Server) tabRight(tab string) store.Right { return s.Renderer.tabRight(tab) }

// formRight returns the right the form posted to path needs; that of an
// administrator for a path without a guard.
func (s *Server) formRight(path string) store.Right {
	handler, _ := s.mux.Handler(&http.Request{Method: http.MethodPost, URL: &url.URL{Path: path}})
	if g, ok := handler.(guarded); ok {
		return g.right(path)
	}
	return store.RightAdmin
}

// CurrentUser returns the signed-in user.
func CurrentUser(r *http.Request) store.User {
	current, _ := r.Context().Value(sessionKey).(signedIn)
	return current.user
}

// remoteAddr returns the client address, honouring X-Forwarded-For only
// when the direct peer is a trusted proxy such as relayd.
func (s *Server) remoteAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	peer = peer.Unmap()
	if _, trusted := s.trustedProxies[peer]; !trusted {
		return peer.String()
	}
	forwarded := r.Header.Get("X-Forwarded-For")
	if forwarded == "" {
		return peer.String()
	}
	parts := strings.Split(forwarded, ",")
	client, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil {
		return peer.String()
	}
	return client.Unmap().String()
}
