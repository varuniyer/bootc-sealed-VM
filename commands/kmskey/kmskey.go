// Package kmskey reads the public halves of KMS keys.
package kmskey

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os/exec"
	"strings"

	"commands/execute"
)

// PublicPEM returns the public half of the key that the ID or alias names, in PEM.
func PublicPEM(key string) ([]byte, error) {
	der, err := execute.Output(exec.Command("aws", "kms", "get-public-key", "--key-id", key, "--query", "PublicKey", "--output", "text"))
	if err != nil {
		return nil, err
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(der))
	if err != nil {
		return nil, err
	}
	if _, err := x509.ParsePKIXPublicKey(decoded); err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: decoded}), nil
}
