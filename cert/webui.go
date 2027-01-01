package cert

import (
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"time"

	"github.com/fromix-de/libgate/atomicfile"
	"github.com/fromix-de/libgate/rootfile"
)

// webValidityYears is the lifetime of a self-signed web interface
// certificate.
const webValidityYears = 5

// WebCertificate loads the certificate of the web interface from certFile
// and keyFile. When neither file exists, it creates a self-signed
// certificate for names and addresses, stores it and reports true.
func WebCertificate(certFile, keyFile string, names []string, addresses []net.IP, now time.Time) (tls.Certificate, bool, error) {
	certExists, err := exists(certFile)
	if err != nil {
		return tls.Certificate{}, false, err
	}
	keyExists, err := exists(keyFile)
	if err != nil {
		return tls.Certificate{}, false, err
	}
	if certExists || keyExists {
		certificate, err := loadPair(certFile, keyFile)
		if err != nil {
			return tls.Certificate{}, false, fmt.Errorf("web interface certificate: %w", err)
		}
		return certificate, false, nil
	}
	certPEM, keyPEM, err := newWebCertificate(names, addresses, now)
	if err != nil {
		return tls.Certificate{}, false, fmt.Errorf("create web interface certificate: %w", err)
	}
	if err := writeNew(keyFile, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, false, err
	}
	if err := writeNew(certFile, certPEM, 0o644); err != nil {
		return tls.Certificate{}, false, errors.Join(err, os.Remove(keyFile))
	}
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	return certificate, true, err
}

// loadPair loads certificate and key. A power failure while WebStore replaced
// them leaves the new certificate with the previous key; the previous
// certificate takes its place again.
func loadPair(certFile, keyFile string) (tls.Certificate, error) {
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err == nil {
		return certificate, nil
	}
	previous, backupErr := tls.LoadX509KeyPair(certFile+rootfile.BackupSuffix, keyFile)
	if backupErr != nil {
		return tls.Certificate{}, err
	}
	certPEM, err := os.ReadFile(certFile + rootfile.BackupSuffix)
	if err != nil {
		return tls.Certificate{}, err
	}
	return previous, atomicfile.Write(certFile, certPEM, 0o644)
}

// newWebCertificate creates a key and a self-signed server certificate. The
// first name is the subject.
func newWebCertificate(names []string, addresses []net.IP, now time.Time) (certPEM, keyPEM []byte, err error) {
	if len(names) == 0 {
		return nil, nil, errors.New("no host name")
	}
	return selfSign(keyECDSA, webValidityYears, now, x509.Certificate{
		Subject:  pkix.Name{CommonName: names[0]},
		DNSNames: names, IPAddresses: addresses,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

// writeNew creates path with data and fails when it exists.
func writeNew(path string, data []byte, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
