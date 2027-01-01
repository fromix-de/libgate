package webui

import (
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pairstate"
)

// Two nodes of a pair have one configuration. It is changed on the active
// node; the passive one refuses every form that is not known to concern
// this node only.

// PairBanner is shown on every page of a node of a pair that is passive or
// has a problem.
type PairBanner struct {
	Passive  bool
	Partner  string
	URL      string // web interface of the partner
	Problems []string
	Severe   bool
}

// localPaths are the forms of the core that concern one node only, with a
// slash at the end for all paths below.
var localPaths = []string{
	signOutPath, directoryTestPath,
	"/settings/activate", "/settings/draft/", // each entry is checked when it is carried out
	"/settings/web", "/settings/web/certificate/",
	"/settings/notifications/", "/settings/backup",
	"/settings/" + TabDocumentation, documentationPath,
	"/anomalies/",
}

func (s *Server) pairStatus() *pairstate.Status {
	if s.Pair == nil {
		return nil
	}
	return s.Pair()
}

// refused reports whether a form of path has to be sent to the partner.
// Modules mark the forms that concern both nodes.
func (s *Server) refused(path string) bool {
	if !s.pairStatus().ReadOnly() {
		return false
	}
	if modulePath(path) != "" {
		return s.shared[path]
	}
	return !slices.ContainsFunc(slices.Concat(localPaths, s.Product.Local), func(local string) bool {
		return path == local || strings.HasSuffix(local, "/") && strings.HasPrefix(path, local)
	})
}

// passive refuses changes of the common configuration on the passive node.
func (s *Server) passive(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && s.refused(r.URL.Path) {
			http.Error(w, s.Renderer.Translator(r).T("pair.refused"), http.StatusLocked)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// pairBanner returns the banner for the state of the pair, nil without need.
func (s *Server) pairBanner(t i18n.Translator) *PairBanner {
	status := s.pairStatus()
	banner := PairBanner{Passive: status.ReadOnly()}
	for _, p := range status.Problems(s.Now()) {
		banner.Problems = append(banner.Problems, p.Text(t, s.Renderer.Location()))
		banner.Severe = banner.Severe || p.Severe
	}
	if !banner.Passive && len(banner.Problems) == 0 {
		return nil
	}
	banner.Partner = status.Partner
	if status.Management != "" {
		// Both nodes use the port of this one unless it was changed.
		u := url.URL{Scheme: "http", Host: status.Management}
		if s.Config.HTTP.TLS {
			u.Scheme = "https"
		}
		if port := config.ListenPort(s.Settings.Common().Web.Listen); port != "" {
			u.Host = net.JoinHostPort(status.Management, port)
		}
		banner.URL = u.String()
	}
	return &banner
}
