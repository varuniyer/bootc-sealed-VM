package machine

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// NewPrivateKey makes a key of algorithm, "ECDSA-P256" or "RSA-2048", and returns it in PKCS #8 and
// its public half in PKIX, both in DER. It fails on every other algorithm.
func NewPrivateKey(algorithm string) (privatePKCS8 []byte, publicPKIX []byte, ok bool) {
	var key crypto.Signer
	var err error
	switch algorithm {
	case "ECDSA-P256":
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case "RSA-2048":
		key, err = rsa.GenerateKey(rand.Reader, 2048)
	default:
		return nil, nil, false
	}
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

// NewX25519Key makes an X25519 key and returns it and its public half, 32 raw bytes each.
func NewX25519Key() (privateKey []byte, publicKey []byte, ok bool) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, false
	}
	return key.Bytes(), key.PublicKey().Bytes(), true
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
		SerialNumber:                serial,
		Subject:                     pkix.Name{CommonName: spec.CommonName},
		NotBefore:                   now,
		NotAfter:                    now.AddDate(0, 0, spec.ValidDays),
		BasicConstraintsValid:       spec.IsCA,
		IsCA:                        spec.IsCA,
		MaxPathLenZero:              spec.MaxPathLenZero,
		PermittedDNSDomainsCritical: spec.NameConstraintsCritical,
		PermittedDNSDomains:         spec.PermittedDNS,
		ExcludedDNSDomains:          spec.ExcludedDNS,
	}
	if spec.CertSign {
		template.KeyUsage = x509.KeyUsageCertSign
	}
	if spec.ServerAuth {
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	if spec.ExcludeEveryIP {
		template.ExcludedIPRanges = []*net.IPNet{{IP: net.IPv4zero.To4(), Mask: net.CIDRMask(0, 32)}, {IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)}}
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
