package certificates

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"
)

func parseCertificate(t *testing.T, certificatePEM string) *x509.Certificate {
	t.Helper()
	block, rest := pem.Decode([]byte(certificatePEM))
	if block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 {
		t.Fatalf("not one PEM certificate: %q", certificatePEM)
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return certificate
}

func parsePrivateKey(t *testing.T, keyPEM string) any {
	t.Helper()
	block, rest := pem.Decode([]byte(keyPEM))
	if block == nil || block.Type != "PRIVATE KEY" || len(rest) != 0 {
		t.Fatalf("not one PKCS #8 PEM key: %q", keyPEM)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestSecurebootCertificate(t *testing.T) {
	kmsKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(kmsKey.Public())
	if err != nil {
		t.Fatal(err)
	}
	certificatePEM, ok := CreateSecurebootCertificate("sealed-Go-Linux", publicDER)
	if !ok {
		t.Fatal("CreateSecurebootCertificate failed")
	}
	certificate := parseCertificate(t, certificatePEM)
	if !kmsKey.PublicKey.Equal(certificate.PublicKey) {
		t.Error("the certificate does not carry the KMS key's public half")
	}
	if certificate.Subject.CommonName != "sealed-Go-Linux Secure Boot" {
		t.Errorf("CN %q", certificate.Subject.CommonName)
	}
	if days := certificate.NotAfter.Sub(certificate.NotBefore).Hours() / 24; days != 36500 {
		t.Errorf("valid for %v days", days)
	}
	if certificate.CheckSignature(certificate.SignatureAlgorithm, certificate.RawTBSCertificate, certificate.Signature) == nil {
		t.Error("the KMS key's public half verifies the signature, so the signing key was not a discarded one")
	}
}

func TestDKIMKey(t *testing.T) {
	keyPEM, publicKeyBase64, ok := CreateDKIMKey()
	if !ok {
		t.Fatal("CreateDKIMKey failed")
	}
	key := parsePrivateKey(t, keyPEM).(*rsa.PrivateKey)
	publicDER, err := base64.StdEncoding.DecodeString(publicKeyBase64)
	if err != nil {
		t.Fatal(err)
	}
	public, err := x509.ParsePKIXPublicKey(publicDER)
	if err != nil {
		t.Fatal(err)
	}
	if key.N.BitLen() != 2048 || !key.PublicKey.Equal(public) {
		t.Errorf("a %d-bit key, or a public half of another key", key.N.BitLen())
	}
}

func TestSESSMTPPasswordMatchesAnIndependentDerivation(t *testing.T) {
	// The expected value comes from a Python hmac implementation of AWS's documented algorithm.
	const want = "BMPPgbAHoFVbze1Ud0oA5uNdXRwUXUZ+qOwphGJbl/cS"
	if got := SESSMTPPassword("wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-2"); got != want {
		t.Errorf("SESSMTPPassword = %q, want %q", got, want)
	}
	if SESSMTPPassword("wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1") == want {
		t.Error("the password does not depend on the region")
	}
}
