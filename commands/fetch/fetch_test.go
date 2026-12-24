package fetch

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestTextRetries(t *testing.T) {
	var pauses []time.Duration
	saved := pause
	pause = func(d time.Duration) { pauses = append(pauses, d) }
	t.Cleanup(func() { pause = saved })
	for name, test := range map[string]struct {
		failures, requests int
		fails              bool
		pauses             []time.Duration
	}{
		"a second request passes": {failures: 1, requests: 2, pauses: []time.Duration{time.Second}},
		"four requests fail":      {failures: 4, requests: 4, fails: true, pauses: []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}},
	} {
		requests := 0
		pauses = nil
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests++
			if requests <= test.failures {
				w.WriteHeader(618)
				return
			}
			w.Write([]byte("content"))
		}))
		content, err := Text(server.URL)
		server.Close()
		if requests != test.requests || (err != nil) != test.fails || !test.fails && content != "content" {
			t.Errorf("%s: %q, %v after %d requests", name, content, err, requests)
		}
		if !slices.Equal(pauses, test.pauses) {
			t.Errorf("%s: paused %v", name, pauses)
		}
	}
}
