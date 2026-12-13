package machine

import (
	"io"
	"net/http"
	"strings"
)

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
