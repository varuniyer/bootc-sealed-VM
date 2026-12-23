package commands

import (
	"io"
	"net/http"
	"time"
)

var now = time.Now

// httpClient uses no proxy and follows no redirect.
var httpClient = &http.Client{
	Transport:     &http.Transport{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var httpSend = func(request *http.Request) (status int, body string, err error) {
	response, err := httpClient.Do(request)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return response.StatusCode, string(data), err
}
