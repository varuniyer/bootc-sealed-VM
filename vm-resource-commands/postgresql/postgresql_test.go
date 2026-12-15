package postgresql

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"

	"vm-resources/internal/testpki"
	"vm-resources/machine"
)

// serveOnce answers one connection as a PostgreSQL server: 'S' to the SSLRequest, the TLS
// handshake, and reply to the StartupMessage, whose user it records.
func serveOnce(t *testing.T, certificate tls.Certificate, reply []byte) (string, chan string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	startups := make(chan string, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		request := make([]byte, 8)
		if _, err := io.ReadFull(connection, request); err != nil || binary.BigEndian.Uint32(request[4:]) != 80877103 {
			return
		}
		connection.Write([]byte{'S'})
		tlsConnection := tls.Server(connection, &tls.Config{Certificates: []tls.Certificate{certificate}})
		header := make([]byte, 4)
		if _, err := io.ReadFull(tlsConnection, header); err != nil {
			return
		}
		body := make([]byte, binary.BigEndian.Uint32(header)-4)
		io.ReadFull(tlsConnection, body)
		startups <- string(body[4:])
		tlsConnection.Write(reply)
	}()
	return listener.Addr().String(), startups
}

// errorResponse is an ErrorResponse message carrying the SQLSTATE code.
func errorResponse(code string) []byte {
	fields := "SFATAL\x00C" + code + "\x00Mtest\x00\x00"
	return append(binary.BigEndian.AppendUint32([]byte{'E'}, uint32(4+len(fields))), fields...)
}

// authenticationRequest is an AuthenticationSASL message offering SCRAM-SHA-256.
var authenticationRequest = append(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32([]byte{'R'}, 23), 10), "SCRAM-SHA-256\x00\x00"...)

func TestFetchPostgreSQLAnswer(t *testing.T) {
	roots, certificate := testpki.IssueServerCertificate(t, "localhost")
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		description string
		reply       []byte
		want        bool
	}{
		{"authentication request", authenticationRequest, true},
		{"starting up", errorResponse("57P03"), false},
		{"no pg_hba.conf entry", errorResponse("28000"), true},
		{"silence after the handshake", nil, false},
	} {
		address, startups := serveOnce(t, certificate, testCase.reply)
		_, port, _ := net.SplitHostPort(address)
		publicKey, answered, accepting, failure := machine.FetchPostgreSQLAnswer(context.Background(), net.JoinHostPort("localhost", port), roots)
		if failure != "" || !answered || accepting != testCase.want || !bytes.Equal(publicKey, leaf.RawSubjectPublicKeyInfo) {
			t.Errorf("%s: got accepting %v, %v, %q, want accepting %v under the certificate's key", testCase.description, accepting, answered, failure, testCase.want)
		}
		if startup := <-startups; !strings.Contains(startup, "user\x00experiments\x00") || strings.Contains(startup, "password") {
			t.Errorf("%s: startup parameters %q", testCase.description, startup)
		}
	}
}

func TestRejectsCertificateForAnotherHost(t *testing.T) {
	roots, certificate := testpki.IssueServerCertificate(t, "vm.example.org")
	address, _ := serveOnce(t, certificate, authenticationRequest)
	_, port, _ := net.SplitHostPort(address)
	if _, _, _, failure := machine.FetchPostgreSQLAnswer(context.Background(), net.JoinHostPort("localhost", port), roots); !strings.Contains(failure, "TLS") {
		t.Errorf("got %q, want a TLS error", failure)
	}
}

func TestServerNotListening(t *testing.T) {
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	address := listener.Addr().String()
	listener.Close()
	if _, answered, _, failure := machine.FetchPostgreSQLAnswer(context.Background(), address, x509.NewCertPool()); answered || failure != "" {
		t.Errorf("got an answer %v, %q, want none and no error", answered, failure)
	}
}

func TestServerClosesDuringHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		io.ReadFull(connection, make([]byte, 8))
		connection.Write([]byte{'S'})
		connection.Close()
	}()
	if _, answered, _, failure := machine.FetchPostgreSQLAnswer(context.Background(), listener.Addr().String(), x509.NewCertPool()); answered || failure != "" {
		t.Errorf("got an answer %v, %q, want none and no error", answered, failure)
	}
}
