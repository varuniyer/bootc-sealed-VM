// Package passwordhash writes PBKDF2-HMAC-SHA-256 hashes in the forms that the VM's services read.
package passwordhash

import (
	"encoding/base64"
	"strconv"
)

// Iterations is the count that OWASP's Password Storage Cheat Sheet gives for PBKDF2-HMAC-SHA-256.
const Iterations = 600_000

// Format returns a hash of Iterations rounds as david and gologdb read it, "pbkdf2-sha256$<n>$<salt>$<key>",
// and for solomail as "$pbkdf2-sha256$i=<n>$<salt>$<key>".
func Format(solomail bool, salt, derived []byte) string {
	prefix := "pbkdf2-sha256$"
	if solomail {
		prefix = "$pbkdf2-sha256$i="
	}
	encode := base64.RawStdEncoding.EncodeToString
	return prefix + strconv.Itoa(Iterations) + "$" + encode(salt) + "$" + encode(derived)
}
