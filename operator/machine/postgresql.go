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
	"time"
)

// postgreSQLAnswer is the answer that UsePostgreSQL installs in place of a server's.
var postgreSQLAnswer func(host string, port string, rootsPEM string) ([]byte, bool, bool, string)

// PostgreSQLAnswer asks the PostgreSQL server at host and port for 30 seconds, under TLS that
// rootsPEM verifies, and returns its certificate's public key in DER, whether the handshake
// finished, and whether it accepts connections. A refused TLS or a failed verification fails.
func PostgreSQLAnswer(host string, port string, rootsPEM string) ([]byte, bool, bool, string) {
	if postgreSQLAnswer != nil {
		return postgreSQLAnswer(host, port, rootsPEM)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(rootsPEM)) {
		return nil, false, false, "the roots for the PostgreSQL server at " + net.JoinHostPort(host, port) + " hold no certificate"
	}
	ctx, cancel := context.WithTimeout(signalContext, 30*time.Second)
	defer cancel()
	return FetchPostgreSQLAnswer(ctx, net.JoinHostPort(host, port), roots)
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
