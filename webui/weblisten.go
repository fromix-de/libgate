package webui

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/settings"
)

// moveWebInterface saves the general settings with a new address of the
// web interface. The new address is opened before the settings are
// written, so that a port in use leaves everything unchanged. Afterwards
// the browser follows to the new address.
func (s *Server) moveWebInterface(w http.ResponseWriter, r *http.Request, values settings.Values) {
	if err := s.Settings.CheckCommon(values, s.Catalog.Languages()); err != nil {
		s.settingsError(w, r, TabWeb, values, s.saveErrorText(r, err))
		return
	}
	if Checking(r) {
		_ = Checked(r, nil)
		return
	}
	previous := s.Settings.Common().Web.Listen
	if s.Listener != nil {
		if err := s.Listener.Rebind(values.Web.Listen); err != nil {
			s.settingsError(w, r, TabWeb, values, listenErrorText(s.Renderer.Translator(r), err))
			return
		}
	}
	if !s.saveSettings(w, r, TabWeb, values) {
		if s.Listener != nil {
			if err := s.Listener.Rebind(previous); err != nil {
				s.Logger.Error("web interface could not return to its previous address", "address", previous, "error", err)
			}
		}
		return
	}
	origin, reachable := webInterfaceOrigin(r, values.Web.Listen, s.Config.HTTP.TLS)
	if reachable {
		ReplayNotice(r, s.Renderer.Translator(r).T("settings.web_moved_to", origin))
		Redirect(w, r, origin+"/settings?tab=web", "web_moved")
		return
	}
	data := s.settingsPage(TabWeb, values)
	data.Notice = s.Renderer.Translator(r).T("settings.web_local_only", origin)
	s.renderSettings(w, r, http.StatusOK, data)
}

// listenErrorText explains why an address could not be opened.
func listenErrorText(t i18n.Translator, err error) string {
	switch {
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return t.T("settings.web_listen_foreign")
	case errors.Is(err, syscall.EADDRINUSE):
		return t.T("settings.web_listen_used")
	}
	return t.T("settings.web_listen_failed", err.Error())
}

// webInterfaceOrigin is the origin under which the browser of r reaches
// the web interface at listen. A port alone or an unspecified address keeps
// the host name of the request. It reports false when the address is a
// loopback address and the request did not come from this system. Of two
// addresses the one of the request counts, else the one of its protocol.
func webInterfaceOrigin(r *http.Request, listen string, useTLS bool) (string, bool) {
	scheme := "http"
	if useTLS {
		scheme = "https"
	}
	addresses := config.ListenAddresses(listen)
	if len(addresses) == 0 {
		return "", false
	}
	target := addresses[0]
	for _, a := range addresses[1:] {
		host, _, _ := net.SplitHostPort(a)
		first, _, _ := net.SplitHostPort(target)
		if current := requestHostname(r); current == host || current != first && strings.HasPrefix(r.RemoteAddr, "[") == strings.HasPrefix(a, "[") {
			target = a
		}
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return "", false
	}
	address, err := netip.ParseAddr(host)
	if host == "" || (err == nil && address.IsUnspecified()) {
		host = requestHostname(r)
	}
	origin := scheme + "://" + net.JoinHostPort(host, port)
	if err == nil && address.IsLoopback() && !fromLoopback(r) {
		return origin, false
	}
	return origin, true
}

func requestHostname(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.Host); err == nil {
		return host
	}
	return strings.Trim(r.Host, "[]")
}

// fromLoopback reports whether the direct peer of r is this system.
func fromLoopback(r *http.Request) bool {
	addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
	return err == nil && addrPort.Addr().Unmap().IsLoopback()
}
