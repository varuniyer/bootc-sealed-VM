package machine

import (
	"context"
	"crypto/x509"
	"net/http"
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
