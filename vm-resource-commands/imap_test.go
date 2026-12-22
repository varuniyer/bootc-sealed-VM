package resources

import (
	"bufio"
	"context"
	"crypto/tls"
	"testing"

	"vm-resources/internal/testpki"
	"vm-resources/machine"
)

// serveIMAP accepts one TLS connection, answers its first command with answer, and sends that
// command to commands.
func serveIMAP(t *testing.T, certificate tls.Certificate, answer string, commands chan string) string {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}})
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
		connection.Write([]byte("* OK ready\r\n"))
		line, err := bufio.NewReader(connection).ReadString('\n')
		if err != nil {
			return
		}
		commands <- line
		connection.Write([]byte("* CAPABILITY IMAP4rev1\r\n" + answer + "\r\n"))
	}()
	return listener.Addr().String()
}

func TestLoginIMAP(t *testing.T) {
	roots, certificate := testpki.IssueServerCertificate(t, "vm.example.ts.net")
	for _, tc := range []struct {
		answer, serverName string
		want               bool
	}{
		{"a OK done", "vm.example.ts.net", true},
		{"a NO refused", "vm.example.ts.net", false},
		{"a OK done", "other.example.ts.net", false},
	} {
		commands := make(chan string, 1)
		address := serveIMAP(t, certificate, tc.answer, commands)
		accepted := machine.LoginIMAP(context.Background(), address, &tls.Config{ServerName: tc.serverName, RootCAs: roots}, "mailbox", `a "quoted\ password`)
		if accepted != tc.want {
			t.Errorf("%q under %s: accepted %t", tc.answer, tc.serverName, accepted)
		}
		if tc.serverName == "vm.example.ts.net" {
			if line := <-commands; line != `a LOGIN "mailbox" "a \"quoted\\ password"`+"\r\n" {
				t.Errorf("the server received %q", line)
			}
		} else if len(commands) != 0 {
			t.Error("the password reached a server whose certificate fails")
		}
	}
}
