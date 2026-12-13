package machine

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"

	"golang.org/x/crypto/bcrypt"
)

func HMACSHA256(key []byte, message []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(message)
	return mac.Sum(nil)
}

// PBKDF2SHA256 returns the length bytes that PBKDF2 with HMAC-SHA-256 derives from password and
// salt in iterations rounds, and fails when crypto/pbkdf2 refuses the parameters.
func PBKDF2SHA256(password string, salt []byte, iterations int, length int) ([]byte, bool) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, length)
	return key, err == nil
}

// BcryptHash returns a bcrypt hash of password at cost under a new salt, and fails when bcrypt
// refuses them, as it refuses a password longer than 72 bytes.
func BcryptHash(password string, cost int) (string, bool) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	return string(hash), err == nil
}

// BcryptMatches reports whether hash is a bcrypt hash of password.
func BcryptMatches(hash string, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
