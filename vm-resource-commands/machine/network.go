package machine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"
)

// mailAnswer answers each MailAccepts in place of the mail server once UseMail installs it.
var mailAnswer func(host string, user string, password string) bool

// ParsesAsCertificates reports whether pem holds at least one certificate in PEM.
func ParsesAsCertificates(pem string) bool {
	return x509.NewCertPool().AppendCertsFromPEM([]byte(pem))
}

// MailAccepts reports whether the JMAP server at host accepts user's login with password within 30
// seconds. The session endpoint answers only a logged-in client, and any failure counts as a
// refusal of the password.
func MailAccepts(host string, user string, password string) bool {
	if mailAnswer != nil {
		return mailAnswer(host, user, password)
	}
	ctx, cancel := context.WithTimeout(signalContext, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/.well-known/jmap", nil)
	if err != nil {
		return false
	}
	request.SetBasicAuth(user, password)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode == http.StatusOK
}

// UseMail has MailAccepts return what answer returns, as a test's fake VM does.
func UseMail(answer func(host string, user string, password string) bool) {
	mailAnswer = answer
}

// DesecSend sends one request to deSEC's API with token in its Authorization header and body as
// its JSON payload, or no payload when body is empty. A detached request runs whatever signal
// arrives and ends after timeoutSeconds, and the others ignore timeoutSeconds.
func DesecSend(method, url, token, body string, detached bool, timeoutSeconds int) (status int, retryAfter string, content string, failure string) {
	ctx, cancel := callContext(detached, timeoutSeconds)
	defer cancel()
	var payload io.Reader
	if body != "" {
		payload = strings.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, url, payload)
	if err != nil {
		return 0, "", "", err.Error()
	}
	request.Header.Set("Authorization", "Token "+token)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	reply, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, "", "", err.Error()
	}
	read, err := io.ReadAll(reply.Body)
	reply.Body.Close()
	if err != nil {
		return 0, "", "", err.Error()
	}
	return reply.StatusCode, reply.Header.Get("Retry-After"), string(read), ""
}

// postgreSQLAnswer is the answer that UsePostgreSQL installs in place of a server's.
var postgreSQLAnswer func(host string, port string, rootsPEM string) ([]byte, bool, bool, string)

// PostgreSQLAnswer asks the PostgreSQL server at host and port for 30 seconds, under TLS that
// rootsPEM verifies, and returns its certificate's public key in DER, whether the handshake
// finished, and whether it accepts connections. A refused TLS or a failed verification fails.
func PostgreSQLAnswer(host string, port string, rootsPEM string) ([]byte, bool, bool, string) {
	address := net.JoinHostPort(host, port)
	if postgreSQLAnswer != nil {
		return postgreSQLAnswer(host, port, rootsPEM)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(rootsPEM)) {
		return nil, false, false, "the roots for the PostgreSQL server at " + address + " hold no certificate"
	}
	ctx, cancel := context.WithTimeout(signalContext, 30*time.Second)
	defer cancel()
	return FetchPostgreSQLAnswer(ctx, address, roots)
}

// FetchPostgreSQLAnswer returns PostgreSQLAnswer's values for the server at address under ctx and
// roots. Any reply but SQLSTATE 57P03 counts as accepting and silence as not, as in pg_isready.
func FetchPostgreSQLAnswer(ctx context.Context, address string, roots *x509.CertPool) ([]byte, bool, bool, string) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, false, false, err.Error()
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, false, false, ""
	}
	defer connection.Close()
	if deadline, set := ctx.Deadline(); set {
		connection.SetDeadline(deadline)
	}
	// 80877103 opens an SSLRequest in PostgreSQL's frontend/backend protocol.
	if _, err := connection.Write(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 8), 80877103)); err != nil {
		return nil, false, false, ""
	}
	sslAnswer := make([]byte, 1)
	if _, err := io.ReadFull(connection, sslAnswer); err != nil {
		return nil, false, false, ""
	}
	if sslAnswer[0] != 'S' {
		return nil, false, false, "the PostgreSQL server at " + address + " refuses TLS"
	}
	tlsConnection := tls.Client(connection, &tls.Config{ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS13})
	// A failed verification is a failure, since a retry meets the same certificate.
	if err := tlsConnection.HandshakeContext(ctx); err != nil {
		var verification *tls.CertificateVerificationError
		if errors.As(err, &verification) {
			return nil, false, false, "TLS with the PostgreSQL server at " + address + ": " + err.Error()
		}
		return nil, false, false, ""
	}
	publicKey := tlsConnection.ConnectionState().PeerCertificates[0].RawSubjectPublicKeyInfo
	parameters := []byte("user\x00experiments\x00database\x00experiments\x00\x00")
	// A StartupMessage opens with its length and protocol version 3.0, which is 3 << 16.
	startup := binary.BigEndian.AppendUint32(nil, uint32(8+len(parameters)))
	startup = append(binary.BigEndian.AppendUint32(startup, 3<<16), parameters...)
	if _, err := tlsConnection.Write(startup); err != nil {
		return publicKey, true, false, ""
	}
	reader := bufio.NewReader(tlsConnection)
	tag, err := reader.ReadByte()
	if err != nil {
		return publicKey, true, false, ""
	}
	if tag != 'E' {
		return publicKey, true, true, ""
	}
	var length uint32
	if err := binary.Read(reader, binary.BigEndian, &length); err != nil || length < 4 {
		return publicKey, true, true, ""
	}
	body := make([]byte, length-4)
	if _, err := io.ReadFull(reader, body); err != nil {
		return publicKey, true, true, ""
	}
	// The ErrorResponse's field of type 'C' holds its SQLSTATE.
	for field := range bytes.SplitSeq(body, []byte{0}) {
		if len(field) > 0 && field[0] == 'C' {
			return publicKey, true, string(field[1:]) != "57P03", ""
		}
	}
	return publicKey, true, true, ""
}

// UsePostgreSQL has PostgreSQLAnswer return what answer returns, as a test's fake VM does.
func UsePostgreSQL(answer func(host string, port string, rootsPEM string) ([]byte, bool, bool, string)) {
	postgreSQLAnswer = answer
}

var smtpServerKey func(host, port, serverName, rootsPEM string) ([]byte, string)

// UseSMTPServerKey has SMTPServerKey return what answer returns, as a test's fake VM does.
func UseSMTPServerKey(answer func(host, port, serverName, rootsPEM string) ([]byte, string)) {
	smtpServerKey = answer
}

// SMTPServerKey starts TLS on the SMTP server at host and port within 30 seconds and returns the
// public key in DER of the certificate it serves for serverName, which TLS verifies against the
// certificates in rootsPEM alone.
func SMTPServerKey(host string, port string, serverName string, rootsPEM string) ([]byte, string) {
	if smtpServerKey != nil {
		return smtpServerKey(host, port, serverName, rootsPEM)
	}
	address := net.JoinHostPort(host, port)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(rootsPEM)) {
		return nil, "the roots for the SMTP server at " + address + " hold no certificate"
	}
	ctx, cancel := context.WithTimeout(signalContext, 30*time.Second)
	defer cancel()
	return FetchSMTPServerKey(ctx, address, serverName, roots)
}

// FetchSMTPServerKey returns SMTPServerKey's values for the server at address under ctx and roots.
func FetchSMTPServerKey(ctx context.Context, address string, serverName string, roots *x509.CertPool) ([]byte, string) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err.Error()
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err.Error()
	}
	defer connection.Close()
	if deadline, set := ctx.Deadline(); set {
		connection.SetDeadline(deadline)
	}
	client, err := smtp.NewClient(connection, host)
	if err != nil {
		return nil, err.Error()
	}
	if err := client.StartTLS(&tls.Config{ServerName: serverName, RootCAs: roots}); err != nil {
		return nil, err.Error()
	}
	state, _ := client.TLSConnectionState()
	client.Quit()
	if len(state.PeerCertificates) == 0 {
		return nil, "the SMTP server at " + address + " served no certificate"
	}
	return state.PeerCertificates[0].RawSubjectPublicKeyInfo, ""
}
