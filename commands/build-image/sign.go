package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

// These are the signing algorithms and the message type that KMS takes.
const (
	rsaSigning   = "RSASSA_PKCS1_V1_5_SHA_256"
	ecdsaSigning = "ECDSA_SHA_256"
	rawMessage   = "RAW"
)

// signWithKMS writes the base64 signature that the KMS key makes over the file to signatureFile. messageType is
// rawMessage for the signed bytes themselves and DIGEST for their SHA-256.
func signWithKMS(key, algorithm, messageType, file, signatureFile string) error {
	signature, err := capture("aws", "kms", "sign", "--key-id", key, "--signing-algorithm", algorithm, "--message-type", messageType,
		"--message", "fileb://"+file, "--query", "Signature", "--output", "text")
	if err != nil {
		return err
	}
	return os.WriteFile(signatureFile, []byte(signature+"\n"), 0o644)
}

func readSignature(signatureFile string) ([]byte, error) {
	encoded, err := os.ReadFile(signatureFile)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.TrimRight(string(encoded), "\n"))
}

// verifySignature fails unless the base64 signature in signatureFile verifies over the file's SHA-256 under the
// PEM public key, an RSA PKCS #1 v1.5 or an ECDSA key.
func verifySignature(publicKeyFile, file, signatureFile string) error {
	encoded, err := os.ReadFile(publicKeyFile)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(encoded)
	if block == nil {
		return errors.New(publicKeyFile + " holds no PEM block")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	message, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	signature, err := readSignature(signatureFile)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(message)
	switch key := parsed.(type) {
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(key, crypto.SHA256, hash[:], signature)
	case *ecdsa.PublicKey:
		if ecdsa.VerifyASN1(key, hash[:], signature) {
			return nil
		}
		return fmt.Errorf("%s fails to verify over %s under %s", signatureFile, file, publicKeyFile)
	}
	return fmt.Errorf("%s holds a key of type %T", publicKeyFile, parsed)
}

func writePublicKey(key, file string) error {
	der, err := capture("aws", "kms", "get-public-key", "--key-id", key, "--query", "PublicKey", "--output", "text")
	if err != nil {
		return err
	}
	decoded, err := base64.StdEncoding.DecodeString(der)
	if err != nil {
		return err
	}
	if _, err := x509.ParsePKIXPublicKey(decoded); err != nil {
		return err
	}
	return os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: decoded}), 0o644)
}
