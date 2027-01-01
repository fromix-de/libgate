package cert

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fromix-de/libgate/rootfile"
)

// maxWebNames limits the host names and addresses of a web interface CSR.
const maxWebNames = 20

// WebStore holds the certificate of the web interface. It hands it to the
// TLS server, replaces it while the server runs and keeps a pending key
// with its certificate signing request until the signed certificate is
// installed. The pending files lie next to the key file.
type WebStore struct {
	certFile, keyFile string
	current           atomic.Pointer[tls.Certificate]
	// generation counts certificate changes; TLS sessions carry it, so
	// that sessions from before a change are not resumed.
	generation atomic.Uint64
	mu         sync.Mutex // serialises changes of the files
}

// NewWebStore returns a store that serves certificate, which was loaded
// from certFile and keyFile.
func NewWebStore(certFile, keyFile string, certificate tls.Certificate) *WebStore {
	store := &WebStore{certFile: certFile, keyFile: keyFile}
	store.current.Store(&certificate)
	return store
}

// GetCertificate serves the current certificate; it is the callback of
// tls.Config.
func (s *WebStore) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return s.current.Load(), nil
}

// serve puts certificate in use. Sessions created before are no longer
// resumed, so that every new connection receives the new certificate.
func (s *WebStore) serve(certificate *tls.Certificate) {
	s.current.Store(certificate)
	s.generation.Add(1)
}

func (s *WebStore) generationTag() []byte {
	return []byte("certificate-generation=" + strconv.FormatUint(s.generation.Load(), 10))
}

// TLSConfig returns the TLS configuration of the web interface. It serves
// the current certificate and refuses to resume TLS sessions from before
// a certificate change: a resumed session sends no certificate, and the
// browser would keep showing the previous one.
func (s *WebStore) TLSConfig() *tls.Config {
	config := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.GetCertificate}
	config.WrapSession = func(state tls.ConnectionState, session *tls.SessionState) ([]byte, error) {
		session.Extra = append(session.Extra, s.generationTag())
		return config.EncryptTicket(state, session)
	}
	config.UnwrapSession = func(identity []byte, state tls.ConnectionState) (*tls.SessionState, error) {
		session, err := config.DecryptTicket(identity, state)
		if err != nil || session == nil {
			return session, err
		}
		current := s.generationTag()
		if !slices.ContainsFunc(session.Extra, func(extra []byte) bool { return bytes.Equal(extra, current) }) {
			return nil, nil // full handshake with the current certificate
		}
		return session, nil
	}
	return config
}

func (s *WebStore) pending() PendingFiles {
	return PendingFiles{Key: s.keyFile + ".pending", CSR: s.keyFile + ".csr"}
}

// WebStatus describes the certificate of the web interface.
type WebStatus struct {
	CertFile, KeyFile string
	Cert              *Certificate
	Names             []string // DNS names and IP addresses of the certificate
	SelfSigned        bool
	Pending           *Pending // open CSR, nil when there is none
}

// Status describes the served certificate and a pending CSR.
func (s *WebStore) Status() (WebStatus, error) {
	status := WebStatus{CertFile: s.certFile, KeyFile: s.keyFile}
	current := s.current.Load()
	if len(current.Certificate) > 0 {
		leaf, err := x509.ParseCertificate(current.Certificate[0])
		if err != nil {
			return status, err
		}
		status.Cert = describeCert(leaf, len(current.Certificate)-1, nil)
		status.Names = certificateNames(leaf)
		status.SelfSigned = selfSigned(leaf)
	}
	var err error
	status.Pending, err = s.pending().Read()
	return status, err
}

func certificateNames(cert *x509.Certificate) []string {
	names := slices.Clone(cert.DNSNames)
	for _, address := range cert.IPAddresses {
		names = append(names, address.String())
	}
	return names
}

// WebCSRRequest are the values of a CSR for the web interface.
type WebCSRRequest struct {
	CommonName   string
	Organization string
	DNSNames     []string
	Addresses    []netip.Addr
	KeyType      string
}

// Validate checks the request. Host names must be valid names; they are
// checked by the caller with the project's validator.
func (r WebCSRRequest) Validate() error {
	if err := (CSRRequest{CommonName: r.CommonName, Organization: r.Organization, KeyType: r.KeyType}).Validate(); err != nil {
		return err
	}
	if len(r.DNSNames)+len(r.Addresses) == 0 {
		return errors.New("at least one host name or IP address is required")
	}
	if len(r.DNSNames)+len(r.Addresses) > maxWebNames {
		return fmt.Errorf("at most %d host names and addresses", maxWebNames)
	}
	return nil
}

// NewHostCSR creates a key and a CSR for the certificate of a TLS server or
// client.
func NewHostCSR(request WebCSRRequest) (keyPEM, csrPEM []byte, err error) {
	if err := request.Validate(); err != nil {
		return nil, nil, err
	}
	template := x509.CertificateRequest{
		Subject:  CSRRequest{CommonName: request.CommonName, Organization: request.Organization}.subject(),
		DNSNames: request.DNSNames,
	}
	for _, address := range request.Addresses {
		template.IPAddresses = append(template.IPAddresses, net.IP(address.AsSlice()))
	}
	return newCSR(request.KeyType, template)
}

// CreateCSR creates a key and a CSR for a server certificate and stores
// both as pending. An existing pending pair is replaced.
func (s *WebStore) CreateCSR(request WebCSRRequest) error {
	keyPEM, csrPEM, err := NewHostCSR(request)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending().Write(keyPEM, csrPEM, -1)
}

// Install checks an uploaded server certificate against the pending key,
// writes certificate and key in place of the current ones and serves them
// at once. The previous pair is kept as .bak.
func (s *WebStore) Install(upload []byte, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keyPEM, err := s.pending().ReadKey()
	if err != nil {
		return err
	}
	certPEM, err := PrepareHost(upload, keyPEM, x509.ExtKeyUsageServerAuth, now)
	if err != nil {
		return err
	}
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	if err := s.replace(&certificate, certPEM, keyPEM); err != nil {
		return err
	}
	return s.pending().Discard()
}

// replace writes certificate and key in place of the current ones, which
// are kept as .bak, and serves them.
func (s *WebStore) replace(certificate *tls.Certificate, certPEM, keyPEM []byte) error {
	err := rootfile.Replace([]rootfile.File{
		{Path: s.certFile, Data: certPEM, Mode: 0o644, UID: -1, GID: -1},
		{Path: s.keyFile, Data: keyPEM, Mode: 0o600, UID: -1, GID: -1},
	}, nil)
	if err != nil {
		return err
	}
	s.serve(certificate)
	return nil
}

// Renew replaces a self-signed certificate by a new one for the host name
// and the current addresses of this system. A certificate of a CA stays: it
// is replaced with a CSR. An open CSR is not touched.
func (s *WebStore) Renew(hostname string, logger *slog.Logger, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	leaf, err := s.leaf()
	if err != nil {
		return err
	}
	if !selfSigned(leaf) {
		return errors.New("the certificate is not self-signed; replace it with a CSR")
	}
	certPEM, keyPEM, err := newWebCertificate(hostNames(hostname), hostAddresses(logger), now)
	if err != nil {
		return err
	}
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	return s.replace(&certificate, certPEM, keyPEM)
}

// Covers reports whether the served certificate is valid for a host name.
func (s *WebStore) Covers(hostname string) bool {
	leaf, err := s.leaf()
	return err == nil && leaf.VerifyHostname(hostname) == nil
}

// leaf returns the served certificate.
func (s *WebStore) leaf() (*x509.Certificate, error) {
	current := s.current.Load()
	if len(current.Certificate) == 0 {
		return nil, errors.New("no certificate")
	}
	return x509.ParseCertificate(current.Certificate[0])
}

// selfSigned reports whether a certificate is signed with its own key.
// CheckSignatureFrom requires a CA; a server certificate signs itself
// without being one.
func selfSigned(leaf *x509.Certificate) bool {
	return leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
}

// Discard removes the pending key and CSR.
func (s *WebStore) Discard() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending().Discard()
}

// Reload reads certificate and key again from their files, after they were
// replaced by hand, and serves them. On an error the current certificate
// stays in use.
func (s *WebStore) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	certificate, err := tls.LoadX509KeyPair(s.certFile, s.keyFile)
	if err != nil {
		return err
	}
	s.serve(&certificate)
	return nil
}
