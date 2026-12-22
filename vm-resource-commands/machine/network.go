package machine

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// mailAnswer answers each MailAccepts in place of the mail server once UseMail installs it.
var mailAnswer func(host string, user string, password string) bool

// Tailscale gives each node an address from these ranges.
var tailnetRanges = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

// MailAccepts reports whether the IMAP server at the node host of this machine's tailnet accepts
// user's login with password. It sends the password only to a ts.net name at a Tailscale address.
func MailAccepts(host string, user string, password string) (bool, string) {
	if mailAnswer != nil {
		return mailAnswer(host, user, password), ""
	}
	ctx, cancel := context.WithTimeout(signalContext, 30*time.Second)
	defer cancel()
	unresolved := "the VM's name " + host + " resolves to no tailnet node, so this machine must run Tailscale with MagicDNS in the VM's tailnet"
	name, err := net.DefaultResolver.LookupCNAME(ctx, host)
	if err != nil {
		return false, unresolved + ": " + err.Error()
	}
	name = strings.TrimSuffix(name, ".")
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", name)
	if err != nil || len(addresses) == 0 || !strings.HasSuffix(name, ".ts.net") {
		return false, unresolved
	}
	address := addresses[0].Unmap()
	if !slices.ContainsFunc(tailnetRanges, func(prefix netip.Prefix) bool { return prefix.Contains(address) }) {
		return false, unresolved
	}
	return LoginIMAP(ctx, netip.AddrPortFrom(address, 993).String(), &tls.Config{ServerName: name}, user, password), ""
}

// LoginIMAP reports whether the IMAP server at address, under TLS that configuration verifies,
// accepts user's login with password. Any failure counts as a refusal.
func LoginIMAP(ctx context.Context, address string, configuration *tls.Config, user string, password string) bool {
	connection, err := (&tls.Dialer{Config: configuration}).DialContext(ctx, "tcp", address)
	if err != nil {
		return false
	}
	defer connection.Close()
	if deadline, set := ctx.Deadline(); set {
		connection.SetDeadline(deadline)
	}
	reader := bufio.NewReader(connection)
	if greeting, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(greeting, "* OK") {
		return false
	}
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	if _, err := io.WriteString(connection, `a LOGIN "`+quote.Replace(user)+`" "`+quote.Replace(password)+"\"\r\n"); err != nil {
		return false
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return false
		}
		if strings.HasPrefix(line, "a ") {
			return strings.HasPrefix(line, "a OK")
		}
	}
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
