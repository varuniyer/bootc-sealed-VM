package machine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/smtp"
	"time"
)

// SMTPServerKey starts TLS on the SMTP server at host and port within 30 seconds and returns the
// public key in DER of the certificate it serves for serverName, which TLS verifies against the
// certificates in rootsPEM alone.
func SMTPServerKey(host string, port string, serverName string, rootsPEM string) ([]byte, string) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(rootsPEM)) {
		return nil, "the roots for the SMTP server at " + net.JoinHostPort(host, port) + " hold no certificate"
	}
	ctx, cancel := context.WithTimeout(signalContext, 30*time.Second)
	defer cancel()
	return FetchSMTPServerKey(ctx, net.JoinHostPort(host, port), serverName, roots)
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
