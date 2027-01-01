package webui

import (
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"strings"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/validate"
)

// The certificate of the web interface: status, replacement by hand and a
// certificate signed by the organisation's own PKI from a CSR created on
// the system.

// webCertView is the certificate part of the settings tab "web".
type webCertView struct {
	Status cert.WebStatus
	Error  string
	// CommonName and Names prefill the CSR form.
	CommonName string
	Names      string
	// Uncovered is the host name if the certificate is not valid for it.
	Uncovered string
}

// loadWebCertificate describes the certificate of the web interface for
// the tab "web". The CSR form is prefilled with the name of the system, the
// name the browser used and the address the web interface listens on.
func (s *Server) loadWebCertificate(r *http.Request, data *settingsPage) {
	if s.WebCertificates == nil {
		return
	}
	view := &webCertView{}
	status, err := s.WebCertificates.Status()
	if err != nil {
		view.Error = err.Error()
	}
	view.Status = status
	system, err := os.Hostname()
	if name := system; err == nil && status.Cert != nil && !s.WebCertificates.Covers(name) {
		view.Uncovered = name
	}
	host := requestHostname(r)
	names := []string{host}
	// The certificate is for the name of the system. The browser may use an
	// address, or another one through a tunnel.
	if name, err := validate.Hostname(system); err == nil && strings.Contains(name, ".") && name != host {
		names = []string{name, host}
	}
	if address, err := netip.ParseAddr(host); err == nil && address.IsLoopback() && len(names) > 1 {
		names = names[:1]
	}
	view.CommonName = names[0]
	if addresses, _, err := config.ParseListen(data.Values.Web.Listen); err == nil {
		for _, a := range addresses {
			if address := a.Addr(); !address.IsUnspecified() && address.String() != host {
				names = append(names, address.String())
			}
		}
	}
	view.Names = strings.Join(names, ", ")
	data.WebCert = view
}

// handleWebCertificate runs one action on the certificate of the web
// interface: csr, install, discard, reload or renew.
func (s *Server) handleWebCertificate(w http.ResponseWriter, r *http.Request) {
	if s.WebCertificates == nil {
		http.NotFound(w, r)
		return
	}
	action := r.PathValue("action")
	var err error
	var details string
	switch action {
	case "csr":
		var request cert.WebCSRRequest
		if request, err = webCSRRequest(r); err == nil {
			err = s.WebCertificates.CreateCSR(request)
		}
		details = fmt.Sprintf("cn=%q names=%d key=%s", request.CommonName, len(request.DNSNames)+len(request.Addresses), request.KeyType)
	case "install":
		var upload []byte
		if upload, err = ReadCertificateUpload(r); err == nil {
			err = s.WebCertificates.Install(upload, s.Now())
		}
	case "discard":
		err = s.WebCertificates.Discard()
	case "reload":
		err = s.WebCertificates.Reload()
	case "renew":
		// The host name can have changed since the start.
		if details, err = os.Hostname(); err == nil {
			err = s.WebCertificates.Renew(details, s.Logger, s.Now())
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if cert.Refused(err) != nil {
			s.Fail(w, r, "/settings?tab=web", err)
			return
		}
		s.settingsError(w, r, TabWeb, s.Settings.Common(), err.Error())
		return
	}
	if err := s.Audit(r.Context(), s.Store.Q(), r, "webcert."+action, details); err != nil {
		s.Logger.Error("audit failed", "error", err)
	}
	if action != "csr" && action != "discard" {
		// The browser keeps its connection, which still carries the previous
		// certificate. Closing it makes the redirect use a new connection.
		w.Header().Set("Connection", "close")
	}
	Redirect(w, r, "/settings?tab=web", "webcert_"+action)
}

// webCSRRequest reads the CSR form. Names are separated by commas or
// spaces; IP addresses become IP entries, everything else must be a host
// name.
func webCSRRequest(r *http.Request) (cert.WebCSRRequest, error) {
	request := cert.WebCSRRequest{
		CommonName:   strings.TrimSpace(r.PostFormValue("common_name")),
		Organization: strings.TrimSpace(r.PostFormValue("organization")),
		KeyType:      r.PostFormValue("key_type"),
	}
	for _, name := range strings.FieldsFunc(r.PostFormValue("names"), func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\r' || c == '\t' }) {
		if address, err := netip.ParseAddr(name); err == nil {
			request.Addresses = append(request.Addresses, address)
			continue
		}
		host, err := validate.Hostname(name)
		if err != nil {
			return request, fmt.Errorf("%q is neither a host name nor an IP address", name)
		}
		request.DNSNames = append(request.DNSNames, host)
	}
	return request, request.Validate()
}

// handleDownloadWebCSR returns the pending CSR of the web interface.
func (s *Server) handleDownloadWebCSR(w http.ResponseWriter, r *http.Request) {
	if s.WebCertificates == nil {
		http.NotFound(w, r)
		return
	}
	status, err := s.WebCertificates.Status()
	if err != nil || status.Pending == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/pkcs10")
	w.Header().Set("Content-Disposition", `attachment; filename="`+s.Product.Info.Service+`-web.csr"`)
	_, _ = w.Write([]byte(status.Pending.CSR))
}
