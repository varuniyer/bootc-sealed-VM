package machine

import (
	"crypto"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"time"
)

func NewRSA2048Key() (privatePKCS8 []byte, publicPKIX []byte, ok bool) {
	return marshalKey(rsa.GenerateKey(rand.Reader, 2048))
}

// marshalKey returns key in PKCS #8 and its public half in PKIX, both in DER.
func marshalKey(key crypto.Signer, err error) (privatePKCS8 []byte, publicPKIX []byte, ok bool) {
	if err != nil {
		return nil, nil, false
	}
	privatePKCS8, err = x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, false
	}
	publicPKIX, err = x509.MarshalPKIXPublicKey(key.Public())
	return privatePKCS8, publicPKIX, err == nil
}

// CreateCertificate returns in DER the certificate that spec describes around the PKIX public key
// subjectPublicKey, signed by the PKCS #8 key signerPKCS8, with a random 128-bit serial number and
// a validity from now for spec.ValidDays days. It fails when a key does not parse.
func CreateCertificate(spec CertificateSpec, subjectPublicKey []byte, signerPKCS8 []byte) ([]byte, bool) {
	publicKey, err := x509.ParsePKIXPublicKey(subjectPublicKey)
	if err != nil {
		return nil, false
	}
	parsedSigner, err := x509.ParsePKCS8PrivateKey(signerPKCS8)
	if err != nil {
		return nil, false
	}
	signer, isSigner := parsedSigner.(crypto.Signer)
	if !isSigner {
		return nil, false
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, false
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: spec.CommonName},
		NotBefore:    now,
		NotAfter:     now.AddDate(0, 0, spec.ValidDays),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, publicKey, signer)
	return der, err == nil
}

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
