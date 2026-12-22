// Package certificates makes the keys and certificates that provision sends the VM or records in
// Parameter Store. Each PEM value carries no final newline, the form the VM's parameters and
// pending secrets hold.
package certificates

import (
	"encoding/base64"
	"encoding/pem"
	"strings"
	"vm-resources/machine"
)

// encodePEM returns der under label as PEM writes it, the BEGIN line, the base64 of der in lines
// of 64 characters, and the END line, with no newline after the END line.
func encodePEM(label string, der []byte) string {
	return strings.TrimSuffix(string(pem.EncodeToMemory(&pem.Block{Type: label, Bytes: der})), "\n")
}

// CreateTunnelCA returns a P-256 key and the CA certificate under which boot-configuration.sh issues
// PostgreSQL's certificate each boot. Its critical name constraint admits the DNS name tunnelName
// alone, its extended key usage admits server certificates alone, and path length 0 admits no CA.
func CreateTunnelCA(repository string, tunnelName string) (string, string, bool) {
	private, public, ok := machine.NewP256Key()
	if !ok {
		return "", "", false
	}
	der, made := machine.CreateCertificate(machine.CertificateSpec{
		CommonName:              repository + " tunnel CA",
		ValidDays:               3650,
		IsCA:                    true,
		MaxPathLenZero:          true,
		ServerAuth:              true,
		NameConstraintsCritical: true,
		PermittedDNS:            []string{tunnelName},
		// A permitted DNS name also admits every name below it, and constrains no IP address.
		ExcludedDNS:    []string{"." + tunnelName},
		ExcludeEveryIP: true,
	}, public, private)
	if !made {
		return "", "", false
	}
	return encodePEM("PRIVATE KEY", private), encodePEM("CERTIFICATE", der), true
}

// CreateSecurebootCertificate returns a certificate around the Secure Boot key's public half, in
// DER, signed by a key it discards, because the firmware matches the certificate itself.
func CreateSecurebootCertificate(repository string, publicKeyDER []byte) (string, bool) {
	discarded, _, ok := machine.NewRSA2048Key()
	if !ok {
		return "", false
	}
	der, made := machine.CreateCertificate(machine.CertificateSpec{CommonName: repository + " Secure Boot", ValidDays: 36500}, publicKeyDER, discarded)
	if !made {
		return "", false
	}
	return encodePEM("CERTIFICATE", der), true
}

// CreateDKIMKey returns an RSA 2048 key and its public half's DER in base64, which the DKIM record's
// p= tag holds.
func CreateDKIMKey() (string, string, bool) {
	private, public, ok := machine.NewRSA2048Key()
	if !ok {
		return "", "", false
	}
	return encodePEM("PRIVATE KEY", private), base64.StdEncoding.EncodeToString(public), true
}

// CreateWebPushKey returns the P-256 key with which Stalwart signs Web Push notifications, and its
// public half, which push subscriptions name.
func CreateWebPushKey() (string, string, bool) {
	private, public, ok := machine.NewP256Key()
	if !ok {
		return "", "", false
	}
	return encodePEM("PRIVATE KEY", private), encodePEM("PUBLIC KEY", public), true
}

// CreateWireguardKey returns an X25519 key and its public half as WireGuard writes them, 32 raw
// bytes in base64.
func CreateWireguardKey() (string, string, bool) {
	private, public, ok := machine.NewX25519Key()
	if !ok {
		return "", "", false
	}
	return base64.StdEncoding.EncodeToString(private), base64.StdEncoding.EncodeToString(public), true
}

// SESSMTPPassword returns the relay password that SES derives from the secret access key of an IAM user
// in region, by AWS's documented chain of HMAC-SHA-256 calls over the date 11111111, the region, ses,
// aws4_request, and SendRawEmail, with version byte 4 before the last digest.
func SESSMTPPassword(secretAccessKey string, region string) string {
	key := []byte("AWS4" + secretAccessKey)
	for _, message := range []string{"11111111", region, "ses", "aws4_request", "SendRawEmail"} {
		key = machine.HMACSHA256(key, []byte(message))
	}
	return base64.StdEncoding.EncodeToString(append([]byte{4}, key...))
}
