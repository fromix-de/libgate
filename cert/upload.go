package cert

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/fromix-de/libgate/atomicfile"
	"github.com/fromix-de/libgate/rootfile"
)

// PendingFiles are the key and the CSR that wait for the signed certificate.
type PendingFiles struct{ Key, CSR string }

// Write stores a new key and its CSR; existing ones are replaced. They belong
// to the account uid, -1 for the calling one, which alone can read the key.
func (p PendingFiles) Write(keyPEM, csrPEM []byte, uid int) error {
	if err := atomicfile.WriteOwned(p.Key, keyPEM, 0o400, uid, -1); err != nil {
		return err
	}
	return atomicfile.WriteOwned(p.CSR, csrPEM, 0o444, uid, -1)
}

// Read describes the CSR; without one it returns nil.
func (p PendingFiles) Read() (*Pending, error) {
	csrPEM, err := rootfile.ReadLimited(p.CSR, MaxPEMBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(p.CSR)
	if err != nil {
		return nil, err
	}
	subject, kind, err := DescribeCSR(csrPEM)
	if err != nil {
		return nil, fmt.Errorf("pending CSR: %w", err)
	}
	return &Pending{Subject: subject, KeyType: kind, CreatedAt: info.ModTime(), CSR: string(csrPEM)}, nil
}

// ReadKey returns the key; without one the error is ErrNoPendingKey.
func (p PendingFiles) ReadKey() ([]byte, error) {
	keyPEM, err := rootfile.ReadLimited(p.Key, MaxPEMBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoPendingKey
	}
	return keyPEM, err
}

// Discard removes both files.
func (p PendingFiles) Discard() error { return rootfile.Remove(p.Key, p.CSR) }

// Reasons to refuse an uploaded certificate, for messages on a page.
var (
	ErrTooLarge      = errors.New("the upload is too large")
	ErrNoPendingKey  = errors.New("no pending key; create a CSR first")
	ErrNoCertificate = errors.New("the upload must contain certificates only, no private key")
	ErrOtherKey      = errors.New("the certificate does not belong to the pending CSR")
	ErrIsCA          = errors.New("the certificate is a CA certificate; an end-entity certificate is needed")
	ErrNotCA         = errors.New("the certificate is not a CA certificate (CA:TRUE, keyCertSign)")
	ErrWrongPurpose  = errors.New("the certificate is not valid for this purpose")
	ErrNotValidNow   = errors.New("the certificate is not valid now")
)

// RefusalReasons lists the reasons above.
var RefusalReasons = []error{ErrTooLarge, ErrNoPendingKey, ErrNoCertificate, ErrOtherKey, ErrIsCA, ErrNotCA, ErrWrongPurpose, ErrNotValidNow}

// Refused returns the reason of err to refuse a certificate, or nil.
func Refused(err error) error {
	for _, reason := range RefusalReasons {
		if errors.Is(err, reason) {
			return reason
		}
	}
	return nil
}

// PrepareCA checks an uploaded CA certificate against the pending key and
// returns the certificates to write, the signed one first.
func PrepareCA(upload, pendingKeyPEM []byte, now time.Time) ([]byte, error) {
	return prepare(upload, pendingKeyPEM, now, func(c *x509.Certificate) error {
		if !signsCertificates(c) {
			return ErrNotCA
		}
		return nil
	})
}

// PrepareHost checks an uploaded certificate for a TLS server or client
// (usage), optionally with its chain, against the pending key and returns the
// certificates to write.
func PrepareHost(upload, pendingKeyPEM []byte, usage x509.ExtKeyUsage, now time.Time) ([]byte, error) {
	return prepare(upload, pendingKeyPEM, now, func(c *x509.Certificate) error {
		if c.IsCA {
			return ErrIsCA
		}
		if len(c.ExtKeyUsage) > 0 && !slices.Contains(c.ExtKeyUsage, usage) && !slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageAny) {
			return fmt.Errorf("%w (extended key usage %s)", ErrWrongPurpose, usage)
		}
		return nil
	})
}

// prepare checks what both kinds of certificates have in common. The upload
// must not contain a private key.
func prepare(upload, pendingKeyPEM []byte, now time.Time, suitable func(*x509.Certificate) error) ([]byte, error) {
	if len(upload) > MaxPEMBytes {
		return nil, ErrTooLarge
	}
	certs, certPEM, keyBlock, err := splitPEM(upload)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrNoCertificate, err)
	case keyBlock != nil || len(certs) == 0:
		return nil, ErrNoCertificate
	}
	block, _ := pem.Decode(pendingKeyPEM)
	if block == nil {
		return nil, errors.New("the pending key is unreadable")
	}
	key, err := parseKey(block)
	if err != nil {
		return nil, err
	}
	if !samePublicKey(key.Public(), certs[0].PublicKey) {
		return nil, ErrOtherKey
	}
	if err := suitable(certs[0]); err != nil {
		return nil, err
	}
	if now.Before(certs[0].NotBefore) || !now.Before(certs[0].NotAfter) {
		return nil, ErrNotValidNow
	}
	return certPEM, nil
}

// signsCertificates reports whether a certificate may sign others.
func signsCertificates(c *x509.Certificate) bool {
	return c.IsCA && c.BasicConstraintsValid && c.KeyUsage&x509.KeyUsageCertSign != 0
}
