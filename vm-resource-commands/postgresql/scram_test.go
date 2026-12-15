package postgresql

import (
	"strings"
	"testing"
)

// PostgreSQL 19.0, from PGDG's RHEL 10 package, made these verifiers with CREATE ROLE ... PASSWORD
// (2026-12-06). The second password holds every printable ASCII character.
var postgresqlVerifiers = map[string]string{
	"test-password": "SCRAM-SHA-256$4096:XrZTz3SoFkQI9xAv/r+nig==$0bZ5obcXPpT37a74fraNjwpJfg18typ9qtJM5wr66+Y=:LnuMZv5Ot2roz6vs2ZAXHzQMZFEIDfXFVaFyuj/krnw=",
	" !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~": "SCRAM-SHA-256$4096:KjWlw/zECPmIvFkwGheAgw==$scQiWYkD7DOv+cLPhl/q5cZOmK5rV/kZvQD6qdMUbwg=:k5T3kmZBqm3zMHXKRLGJuHPlkk8FGyi3OB6Z1Mrk134=",
}

func TestSCRAMVerifiesPostgreSQLVerifiers(t *testing.T) {
	for password, verifier := range postgresqlVerifiers {
		if !SCRAMVerifies(password, verifier) {
			t.Errorf("PostgreSQL's verifier for %q fails", password)
		}
		if SCRAMVerifies(password+"x", verifier) {
			t.Errorf("another password verifies against %q's verifier", password)
		}
	}
}

func TestSCRAMVerifier(t *testing.T) {
	verifier, failure := NewSCRAMVerifier("test-password")
	if failure != "" {
		t.Fatal(failure)
	}
	if !strings.HasPrefix(verifier, "SCRAM-SHA-256$4096:") || verifier == postgresqlVerifiers["test-password"] {
		t.Fatalf("verifier %q", verifier)
	}
	if !SCRAMVerifies("test-password", verifier) || SCRAMVerifies("test-passwore", verifier) {
		t.Error("the new verifier does not verify its password alone")
	}
	other, failure := NewSCRAMVerifier("test-password")
	if failure != "" || other == verifier {
		t.Error("two verifiers share a salt")
	}
	for _, malformed := range []string{"", "md5abc", "SCRAM-SHA-256$4096:%%%$a:b", "SCRAM-SHA-256$4096:c2FsdA=="} {
		if SCRAMVerifies("test-password", malformed) {
			t.Errorf("malformed verifier %q verifies", malformed)
		}
	}
}
