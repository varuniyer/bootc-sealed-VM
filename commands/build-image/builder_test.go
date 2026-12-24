package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"slices"
	"strings"
	"testing"
)

// The fake machine downloads nothing, so this test writes the files that the downloads would leave.
func TestImportBuilderTakesOnlyTheSignedArchive(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	archive := make([]byte, chunkSize+1)
	first, second := sha256.Sum256(archive[:chunkSize]), sha256.Sum256(archive[chunkSize:])
	signed, err := json.Marshal(map[string]any{"release": 7, "version": "v1", "builder": map[string]any{
		"size": len(archive), "chunk_sha256": []string{hex.EncodeToString(first[:]), hex.EncodeToString(second[:])}}})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(signed)
	signature, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	latest := base64.StdEncoding.EncodeToString(signature) + "\n" + string(signed)
	altered := slices.Clone(archive)
	altered[chunkSize] = 1
	for name, test := range map[string]struct {
		latest   string
		archive  []byte
		imported bool
	}{
		"signed":           {latest, archive, true},
		"altered archive":  {latest, altered, false},
		"longer archive":   {latest, append(slices.Clone(archive), 0), false},
		"altered manifest": {latest + " ", archive, false},
		"no signature":     {string(signed), archive, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			for file, content := range map[string][]byte{builderPublicKeyFile: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public}),
				"builder-latest": []byte(test.latest), "builder.tar": test.archive} {
				if err := os.WriteFile(file, content, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			err := (&build{builderBucket: "builders"}).importBuilder()
			imported := slices.ContainsFunc(m.lines, func(line string) bool { return strings.HasPrefix(line, "podman import") })
			if (err == nil) != test.imported || imported != test.imported {
				t.Errorf("returned %v after %v", err, m.lines)
			}
		})
	}
}
