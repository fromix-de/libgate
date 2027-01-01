package cert

import (
	"bytes"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fromix-de/libgate/rootfile"
)

func TestWebCertificateIsCreatedOnceAndReused(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "webui.crt"), filepath.Join(dir, "webui.key")
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	addresses := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv4(192, 0, 2, 10)}

	created, isNew, err := WebCertificate(certFile, keyFile, []string{"proxy01", "localhost"}, addresses, now)
	if err != nil || !isNew {
		t.Fatalf("create: %v, new %v", err, isNew)
	}
	leaf, err := x509.ParseCertificate(created.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if leaf.Subject.CommonName != "proxy01" || leaf.VerifyHostname("192.0.2.10") != nil || leaf.VerifyHostname("localhost") != nil {
		t.Fatalf("names: %v %v", leaf.DNSNames, leaf.IPAddresses)
	}
	if !leaf.NotAfter.Equal(now.AddDate(webValidityYears, 0, 0)) {
		t.Fatalf("not after %v", leaf.NotAfter)
	}

	loaded, isNew, err := WebCertificate(certFile, keyFile, []string{"other"}, nil, now)
	if err != nil || isNew || string(loaded.Certificate[0]) != string(created.Certificate[0]) {
		t.Fatalf("reuse: %v, new %v", err, isNew)
	}
}

// TestWebCertificateAfterPowerFailure: only the certificate was replaced.
func TestWebCertificateAfterPowerFailure(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	certFile, keyFile := filepath.Join(dir, "webui.crt"), filepath.Join(dir, "webui.key")
	previous, _, err := WebCertificate(certFile, keyFile, []string{"proxy01"}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(certFile, certFile+rootfile.BackupSuffix); err != nil {
		t.Fatal(err)
	}
	next, _, err := newWebCertificate([]string{"proxy02"}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certFile, next, 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second start finds the pair in place
		loaded, isNew, err := WebCertificate(certFile, keyFile, []string{"proxy01"}, nil, now)
		if err != nil || isNew || !bytes.Equal(loaded.Certificate[0], previous.Certificate[0]) {
			t.Fatalf("start: %v, new %v", err, isNew)
		}
		if err := os.Remove(certFile + rootfile.BackupSuffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestWebCertificateRejectsHalfAPair(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "webui.crt"), filepath.Join(dir, "webui.key")
	if err := os.WriteFile(keyFile, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WebCertificate(certFile, keyFile, []string{"proxy01"}, nil, time.Now()); err == nil {
		t.Fatal("a key without certificate was accepted")
	}
	if _, err := os.Stat(certFile); err == nil {
		t.Fatal("certificate created next to an existing key")
	}
}
