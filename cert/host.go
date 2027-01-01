package cert

import (
	"crypto/tls"
	"log/slog"
	"net"
	"time"
)

// HostCertificate loads the certificate of the web interface or creates a
// self-signed one for the host name and the addresses of this system.
func HostCertificate(certFile, keyFile, hostname string, logger *slog.Logger) (tls.Certificate, error) {
	certificate, created, err := WebCertificate(certFile, keyFile, hostNames(hostname), hostAddresses(logger), time.Now())
	if err != nil {
		return tls.Certificate{}, err
	}
	if created {
		logger.Info("self-signed web interface certificate created", "path", certFile)
	}
	return certificate, nil
}

func hostNames(hostname string) []string { return []string{hostname, "localhost"} }

// hostAddresses returns the loopback addresses and those of the interfaces.
func hostAddresses(logger *slog.Logger) []net.IP {
	addresses := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	interfaceAddresses, err := net.InterfaceAddrs()
	if err != nil {
		logger.Warn("interface addresses unknown, certificate covers loopback only", "error", err)
	}
	for _, address := range interfaceAddresses {
		if network, ok := address.(*net.IPNet); ok && !network.IP.IsLoopback() && !network.IP.IsLinkLocalUnicast() {
			addresses = append(addresses, network.IP)
		}
	}
	return addresses
}
