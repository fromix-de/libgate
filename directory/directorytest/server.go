// Package directorytest is a small directory service for tests: an LDAPS
// server on the loopback interface with a certificate of its own CA.
package directorytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

// User is an account of the directory.
type User struct {
	Password string
	// Account is the sAMAccountName and DN the entry of the user.
	Account, DN string
	Groups      []string // DNs
}

// Server is a running directory service.
type Server struct {
	Address string // host:port
	CA      string // PEM

	// Careless ignores the filter of a search for a single entry, as some
	// servers do.
	Careless bool

	mu      sync.Mutex
	users   map[string]User // by the name of the bind
	filters []string
}

// Set adds or replaces the user that binds with name.
func (s *Server) Set(name string, user User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[name] = user
}

// Filters returns the filters of all searches so far.
func (s *Server) Filters() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.filters)
}

// Start starts a server that ends with the test.
func Start(t *testing.T) *Server {
	t.Helper()
	certificate, ca := certificates(t)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	s := &Server{Address: listener.Addr().String(), CA: ca, users: map[string]User{}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func certificates(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	fatal := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	issue := func(template, parent *x509.Certificate, signer *ecdsa.PrivateKey) ([]byte, *ecdsa.PrivateKey) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		fatal(err)
		template.NotBefore, template.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		if signer == nil {
			signer = key
		}
		der, err := x509.CreateCertificate(rand.Reader, template, parent, key.Public(), signer)
		fatal(err)
		return der, key
	}
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	rootDER, rootKey := issue(root, root, nil)
	server := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "directory"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	serverDER, serverKey := issue(server, root, rootKey)
	return tls.Certificate{Certificate: [][]byte{serverDER}, PrivateKey: serverKey},
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER}))
}

func (s *Server) serve(conn net.Conn) {
	defer conn.Close()
	var bound User
	for {
		packet, err := ber.ReadPacket(conn)
		if err != nil || len(packet.Children) < 2 {
			return
		}
		id, request := packet.Children[0].Value.(int64), packet.Children[1]
		var answers []*ber.Packet
		switch request.Tag {
		case ldap.ApplicationBindRequest:
			s.mu.Lock()
			user, ok := s.users[request.Children[1].Value.(string)]
			s.mu.Unlock()
			code := uint16(ldap.LDAPResultInvalidCredentials)
			if ok && request.Children[2].Data.String() == user.Password {
				bound, code = user, ldap.LDAPResultSuccess
			}
			answers = append(answers, result(ldap.ApplicationBindResponse, code))
		case ldap.ApplicationExtendedRequest:
			answer := result(ldap.ApplicationExtendedResponse, ldap.LDAPResultSuccess)
			answer.AppendChild(ber.NewString(ber.ClassContext, ber.TypePrimitive, 11, `u:TEST\`+bound.Account, "authzId"))
			answers = append(answers, answer)
		case ldap.ApplicationSearchRequest:
			for _, dn := range s.search(bound, request) {
				entry := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultEntry, nil, "entry")
				entry.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, dn, "dn"))
				entry.AppendChild(s.members(dn))
				answers = append(answers, entry)
			}
			answers = append(answers, result(ldap.ApplicationSearchResultDone, ldap.LDAPResultSuccess))
		default:
			return
		}
		for _, answer := range answers {
			message := ber.NewSequence("message")
			message.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, "id"))
			message.AppendChild(answer)
			if _, err := conn.Write(message.Bytes()); err != nil {
				return
			}
		}
	}
}

func result(tag ber.Tag, code uint16) *ber.Packet {
	answer := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "result")
	answer.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, int64(code), "code"))
	answer.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "matched"))
	answer.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "message"))
	return answer
}

// search answers the two searches of package directory: that of an account
// below the domain and that of a group with the user as a member.
func (s *Server) search(bound User, request *ber.Packet) []string {
	base := request.Children[0].Value.(string)
	filter, err := ldap.DecompileFilter(request.Children[6])
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.filters = append(s.filters, filter)
	if request.Children[1].Value.(int64) == ldap.ScopeWholeSubtree {
		var found []string
		for _, user := range s.users {
			if strings.HasSuffix(user.DN, base) && strings.Contains(strings.ToLower(filter), strings.ToLower("(sAMAccountName="+ldap.EscapeFilter(user.Account)+")")) &&
				!slices.Contains(found, user.DN) {
				found = append(found, user.DN)
			}
		}
		return found
	}
	member := slices.Contains(bound.Groups, base) && strings.Contains(filter, "="+ldap.EscapeFilter(bound.DN)+")")
	if s.Careless || filter == "(objectClass=*)" || member != strings.HasPrefix(filter, "(!") {
		return []string{base}
	}
	return nil
}

// members lists the users of a group as attributes of its entry.
func (s *Server) members(group string) *ber.Packet {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "values")
	for _, user := range s.users {
		if slices.Contains(user.Groups, group) {
			values.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, user.DN, "value"))
		}
	}
	attributes := ber.NewSequence("attributes")
	if len(values.Children) > 0 {
		attribute := ber.NewSequence("attribute")
		attribute.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "member", "type"))
		attribute.AppendChild(values)
		attributes.AppendChild(attribute)
	}
	return attributes
}
