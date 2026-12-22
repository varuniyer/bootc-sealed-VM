package certificates

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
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

// The names and extended key usages of template decide what the leaf that issueLeaf signs admits.
func issueLeaf(t *testing.T, ca *x509.Certificate, caKey any, template x509.Certificate) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template.SerialNumber, template.NotBefore, template.NotAfter, template.KeyUsage = big.NewInt(2), now.Add(-time.Minute), now.Add(time.Hour), x509.KeyUsageDigitalSignature
	der, err := x509.CreateCertificate(rand.Reader, &template, ca, key.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func TestTunnelCA(t *testing.T) {
	keyPEM, certificatePEM, ok := CreateTunnelCA("bootc-sealed-vm", "vm.example.org")
	if !ok {
		t.Fatal("CreateTunnelCA failed")
	}
	if strings.HasSuffix(keyPEM, "\n") || strings.HasSuffix(certificatePEM, "\n") {
		t.Error("a PEM value ends in a newline")
	}
	ca := parseCertificate(t, certificatePEM)
	key := parsePrivateKey(t, keyPEM)
	if !key.(*ecdsa.PrivateKey).PublicKey.Equal(ca.PublicKey) {
		t.Error("the key is not the certificate's")
	}
	if ca.Subject.CommonName != "bootc-sealed-vm tunnel CA" || !ca.IsCA || ca.MaxPathLen != 0 || !ca.MaxPathLenZero || ca.KeyUsage != x509.KeyUsageCertSign {
		t.Errorf("CA fields: CN %q, CA %t, path length %d, key usage %v", ca.Subject.CommonName, ca.IsCA, ca.MaxPathLen, ca.KeyUsage)
	}
	if !ca.PermittedDNSDomainsCritical || len(ca.PermittedDNSDomains) != 1 || ca.PermittedDNSDomains[0] != "vm.example.org" {
		t.Errorf("name constraint: critical %t, permitted %v", ca.PermittedDNSDomainsCritical, ca.PermittedDNSDomains)
	}
	if !slices.Equal(ca.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) {
		t.Errorf("extended key usage %v", ca.ExtKeyUsage)
	}
	if days := ca.NotAfter.Sub(ca.NotBefore).Hours() / 24; days != 3650 {
		t.Errorf("valid for %v days", days)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	serverAuth := []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	if _, err := issueLeaf(t, ca, key, x509.Certificate{Subject: pkix.Name{CommonName: "vm.example.org"}, DNSNames: []string{"vm.example.org"}, ExtKeyUsage: serverAuth}).Verify(x509.VerifyOptions{DNSName: "vm.example.org", Roots: roots}); err != nil {
		t.Errorf("a certificate for the tunnel name fails: %v", err)
	}
	for _, name := range []string{"other.example.org", "anything.vm.example.org"} {
		if _, err := issueLeaf(t, ca, key, x509.Certificate{DNSNames: []string{name}, ExtKeyUsage: serverAuth}).Verify(x509.VerifyOptions{DNSName: name, Roots: roots}); err == nil {
			t.Errorf("the name constraint admits %s", name)
		}
	}
	for _, address := range []string{"192.168.1.1", "2001:db8::1"} {
		if _, err := issueLeaf(t, ca, key, x509.Certificate{IPAddresses: []net.IP{net.ParseIP(address)}, ExtKeyUsage: serverAuth}).Verify(x509.VerifyOptions{DNSName: address, Roots: roots}); err == nil {
			t.Errorf("the name constraint admits the IP address %s", address)
		}
	}
	mail := issueLeaf(t, ca, key, x509.Certificate{EmailAddresses: []string{"mailbox@example.net"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection, x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageCodeSigning}})
	for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection, x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageCodeSigning} {
		if _, err := mail.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{usage}}); err == nil {
			t.Errorf("the CA admits a certificate for an email address under the extended key usage %v", usage)
		}
	}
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
	certificatePEM, ok := CreateSecurebootCertificate("bootc-sealed-vm", publicDER)
	if !ok {
		t.Fatal("CreateSecurebootCertificate failed")
	}
	certificate := parseCertificate(t, certificatePEM)
	if !kmsKey.PublicKey.Equal(certificate.PublicKey) {
		t.Error("the certificate does not carry the KMS key's public half")
	}
	if certificate.Subject.CommonName != "bootc-sealed-vm Secure Boot" {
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

func TestWebPushKey(t *testing.T) {
	keyPEM, publicKeyPEM, ok := CreateWebPushKey()
	if !ok {
		t.Fatal("CreateWebPushKey failed")
	}
	key := parsePrivateKey(t, keyPEM).(*ecdsa.PrivateKey)
	block, _ := pem.Decode([]byte(publicKeyPEM))
	if block == nil || block.Type != "PUBLIC KEY" || strings.HasSuffix(publicKeyPEM, "\n") {
		t.Fatalf("public half %q", publicKeyPEM)
	}
	public, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if key.Curve != elliptic.P256() || !key.PublicKey.Equal(public) {
		t.Error("not a P-256 key, or a public half of another key")
	}
}

func TestWireguardKey(t *testing.T) {
	privateKeyBase64, publicKeyBase64, ok := CreateWireguardKey()
	if !ok {
		t.Fatal("CreateWireguardKey failed")
	}
	raw, err := base64.StdEncoding.DecodeString(privateKeyBase64)
	if err != nil || len(raw) != 32 {
		t.Fatalf("private key %q", privateKeyBase64)
	}
	key, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	if base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()) != publicKeyBase64 {
		t.Error("the public key is not the private key's")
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
