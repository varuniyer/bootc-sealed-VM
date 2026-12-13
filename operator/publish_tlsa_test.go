package resources

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/pem"
	"net"
	"os/exec"
	"strings"
	"testing"

	"vm-resources/internal/testpki"
	"vm-resources/machine"
)

// serveSMTP answers one SMTP session that offers STARTTLS and serves certificate after it.
func serveSMTP(t *testing.T, certificate tls.Certificate) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		var session net.Conn = connection
		reader := bufio.NewReader(session)
		session.Write([]byte("220 mail.example.org ESMTP\r\n"))
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch command := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(command, "EHLO"):
				session.Write([]byte("250-mail.example.org\r\n250 STARTTLS\r\n"))
			case command == "STARTTLS":
				session.Write([]byte("220 ready\r\n"))
				tlsConnection := tls.Server(connection, &tls.Config{Certificates: []tls.Certificate{certificate}})
				if tlsConnection.Handshake() != nil {
					return
				}
				session, reader = tlsConnection, bufio.NewReader(tlsConnection)
			case command == "QUIT":
				session.Write([]byte("221 bye\r\n"))
				return
			}
		}
	}()
	return listener.Addr().String()
}

func TestFetchSMTPKeyHashMatchesOpenSSL(t *testing.T) {
	roots, certificate := testpki.IssueServerCertificate(t, "mail.example.org")
	publicKey, failure := machine.FetchSMTPServerKey(context.Background(), serveSMTP(t, certificate), "mail.example.org", roots)
	if failure != "" {
		t.Fatal(failure)
	}
	keyHash := hex.EncodeToString(machine.SHA256(publicKey))
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("no openssl to compare with")
	}
	// openssl computes the TLSA data independently: the certificate's public key in DER, hashed.
	pipeline := exec.Command("sh", "-c", "openssl x509 -pubkey -noout | openssl pkey -pubin -outform DER | sha256sum | cut -d' ' -f1")
	pipeline.Stdin = strings.NewReader(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})))
	expected, err := pipeline.Output()
	if err != nil {
		t.Fatal(err)
	}
	if keyHash != strings.TrimSpace(string(expected)) {
		t.Errorf("hash %s, openssl's %s", keyHash, expected)
	}
}

func TestFetchSMTPKeyHashRejectsOtherName(t *testing.T) {
	roots, certificate := testpki.IssueServerCertificate(t, "mail.example.net")
	if _, failure := machine.FetchSMTPServerKey(context.Background(), serveSMTP(t, certificate), "mail.example.org", roots); failure == "" {
		t.Error("accepted a certificate for another name")
	}
}

func TestFetchSMTPKeyHashRejectsOtherRoot(t *testing.T) {
	_, certificate := testpki.IssueServerCertificate(t, "mail.example.org")
	otherRoots, _ := testpki.IssueServerCertificate(t, "mail.example.org")
	if _, failure := machine.FetchSMTPServerKey(context.Background(), serveSMTP(t, certificate), "mail.example.org", otherRoots); failure == "" {
		t.Error("accepted a certificate from a CA outside the roots")
	}
}
