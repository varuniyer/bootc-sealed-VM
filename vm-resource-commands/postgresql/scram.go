// Package postgresql makes and checks the SCRAM-SHA-256 verifiers that PostgreSQL stores for a
// password.
package postgresql

import (
	"crypto/subtle"
	"encoding/base64"
	"strconv"
	"strings"
	"vm-resources/machine"
)

// scramIterations is PostgreSQL's default scram_iterations.
const scramIterations = 4096

const scramPrefix = "SCRAM-SHA-256$"

// scramKeys returns the StoredKey and ServerKey of RFC 5802 for password and salt, and fails when
// PBKDF2 refuses the parameters.
func scramKeys(password string, salt []byte, iterations int) ([]byte, []byte, bool) {
	var none []byte
	salted, ok := machine.PBKDF2SHA256(password, salt, iterations, 32)
	if !ok {
		return none, none, false
	}
	return machine.SHA256(machine.HMACSHA256(salted, []byte("Client Key"))), machine.HMACSHA256(salted, []byte("Server Key")), true
}

// decodeBase64 decodes padded standard base64 with zero trailing bits, and fails on the line breaks
// that the standard decoder skips.
func decodeBase64(encoded string) ([]byte, error) {
	if strings.ContainsAny(encoded, "\r\n") {
		return nil, base64.CorruptInputError(0)
	}
	return base64.StdEncoding.Strict().DecodeString(encoded)
}

// NewSCRAMVerifier returns the SCRAM-SHA-256 verifier that PostgreSQL stores for password, under a
// new 16-byte salt. PostgreSQL applies SASLprep first, which leaves printable ASCII unchanged, so
// the password must be printable ASCII.
func NewSCRAMVerifier(password string) (string, string) {
	salt, ok := machine.RandomBytes(16)
	if !ok {
		return "", "the operating system's random number generator failed"
	}
	storedKey, serverKey, okKeys := scramKeys(password, salt, scramIterations)
	if !okKeys {
		return "", "PBKDF2 refused the parameters of a SCRAM-SHA-256 verifier"
	}
	return scramPrefix + strconv.Itoa(scramIterations) + ":" + base64.StdEncoding.EncodeToString(salt) + "$" + base64.StdEncoding.EncodeToString(storedKey) + ":" + base64.StdEncoding.EncodeToString(serverKey), ""
}

// SCRAMVerifies reports whether verifier, in PostgreSQL's form
// SCRAM-SHA-256$<iterations>:<salt>$<StoredKey>:<ServerKey> with each key in base64, was made from
// password.
func SCRAMVerifies(password string, verifier string) bool {
	rest, found := strings.CutPrefix(verifier, scramPrefix)
	if !found {
		return false
	}
	fields := strings.Split(rest, "$")
	if len(fields) != 2 {
		return false
	}
	head := strings.Split(fields[0], ":")
	keys := strings.Split(fields[1], ":")
	if len(head) != 2 || len(keys) != 2 {
		return false
	}
	if len(head[0]) > 18 || strings.HasPrefix(head[0], "+") || strings.HasPrefix(head[0], "-") {
		return false
	}
	iterations, err := strconv.Atoi(head[0])
	salt, errSalt := decodeBase64(head[1])
	stored, errStored := decodeBase64(keys[0])
	server, errServer := decodeBase64(keys[1])
	if err != nil || errSalt != nil || errStored != nil || errServer != nil {
		return false
	}
	storedKey, serverKey, ok := scramKeys(password, salt, iterations)
	return ok && subtle.ConstantTimeCompare(storedKey, stored) == 1 && subtle.ConstantTimeCompare(serverKey, server) == 1
}
