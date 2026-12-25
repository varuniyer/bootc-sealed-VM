package resources

import (
	"bytes"
	"commands/passwordhash"
	"encoding/base64"
	"strconv"
	"strings"
	"vm-resources/machine"
	"vm-resources/parameters"
)

// mailPasswordHashSecrets names the hashes of the one mail password, which solomail and david check.
var mailPasswordHashSecrets = []string{parameters.MailPasswordHashSecret, parameters.DavidPasswordHashSecret}

// addPasswordHash adds a PBKDF2-HMAC-SHA-256 hash of password to secrets under key, unless the pending
// hash under key matches password, since each new hash takes a new salt.
func addPasswordHash(secrets []machine.KeyValue, pending []machine.KeyValue, key string, password string) ([]machine.KeyValue, string) {
	if hash, found := valueOf(pending, key); found {
		fields := strings.Split(strings.TrimPrefix(hash, "$"), "$")
		if len(fields) == 4 {
			iterations, iterationsErr := strconv.Atoi(strings.TrimPrefix(fields[1], "i="))
			salt, saltErr := base64.RawStdEncoding.DecodeString(fields[2])
			stored, storedErr := base64.RawStdEncoding.DecodeString(fields[3])
			if iterationsErr == nil && saltErr == nil && storedErr == nil {
				if derived, ok := machine.PBKDF2SHA256(password, salt, iterations, len(stored)); ok && bytes.Equal(derived, stored) {
					return secrets, ""
				}
			}
		}
	}
	salt, made := machine.RandomBytes(16)
	derived, ok := machine.PBKDF2SHA256(password, salt, passwordhash.Iterations, 32)
	if !made || !ok {
		return secrets, "the password could not be hashed"
	}
	return append(secrets, machine.KeyValue{Key: key, Value: passwordhash.Format(key == parameters.MailPasswordHashSecret, salt, derived)}), ""
}
