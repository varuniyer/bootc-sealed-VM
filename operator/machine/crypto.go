package machine

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"time"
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
