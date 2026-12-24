package main

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"commands"
)

const (
	// builderPublicKeyFile holds the public half of the key with which confined's CI signs each builder.
	builderPublicKeyFile = "builder-signing-key.pub"
	// chunkSize is the number of bytes that each of the manifest's SHA-256 hashes covers.
	chunkSize = 4 << 20
)

// importBuilder downloads the builder that confined's CI published last and tags it localhost/source-builder. It
// takes the archive only under the signed manifest that latest holds.
func (b *build) importBuilder() error {
	if err := run("aws", "s3api", "get-object", "--bucket", b.builderBucket, "--key", "latest", "builder-latest"); err != nil {
		return err
	}
	// The object is a line with the base64 signature over the manifest that follows it.
	object, err := os.ReadFile("builder-latest")
	if err != nil {
		return err
	}
	encodedSignature, manifest, hasSignatureLine := strings.Cut(string(object), "\n")
	signature, err := base64.StdEncoding.DecodeString(encodedSignature)
	if !hasSignatureLine || err != nil {
		return errors.New("the builder's latest object lacks a signature line")
	}
	publicKey, err := os.ReadFile(builderPublicKeyFile)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(publicKey)
	if block == nil {
		return errors.New(builderPublicKeyFile + " holds no PEM block")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(manifest))
	if key, ok := parsed.(*ecdsa.PublicKey); !ok || !ecdsa.VerifyASN1(key, digest[:], signature) {
		return errors.New("the signature of the builder's latest object does not verify under " + builderPublicKeyFile)
	}
	start, ok := commands.DocumentStart(manifest)
	if !ok {
		return errors.New("the builder's manifest is no JSON value")
	}
	var hasRelease, hasVersion, hasSize, hasChunks bool
	var release, size int
	var versionID string
	var chunkHashes []string
	release, hasRelease = integerMember(manifest, start, "release")
	if position, ok := memberPosition(manifest, start, "version"); ok {
		versionID, hasVersion = commands.StringAt(manifest, position)
	}
	if described, ok := memberPosition(manifest, start, "builder"); ok {
		size, hasSize = integerMember(manifest, described, "size")
		if list, ok := memberPosition(manifest, described, "chunk_sha256"); ok {
			var items []int
			items, hasChunks = commands.ItemStarts(manifest, list)
			for _, item := range items {
				chunk, ok := commands.StringAt(manifest, item)
				hasChunks = hasChunks && ok
				chunkHashes = append(chunkHashes, chunk)
			}
		}
	}
	if !hasRelease || !hasVersion || !hasSize || !hasChunks {
		return errors.New("the builder's manifest lacks a release, version, size, or chunk_sha256")
	}
	fmt.Println("The builder is release", release)
	// Without a version, a CI run that ends between the two downloads replaces the archive.
	if err := run("aws", "s3api", "get-object", "--bucket", b.builderBucket, "--key", "builder.tar", "--version-id", versionID, "builder.tar"); err != nil {
		return err
	}
	// The archive must hold exactly the bytes that the manifest states.
	archive, err := os.Open("builder.tar")
	if err != nil {
		return err
	}
	defer archive.Close()
	information, err := archive.Stat()
	if err != nil {
		return err
	}
	if information.Size() != int64(size) || len(chunkHashes) != (size+chunkSize-1)/chunkSize {
		return fmt.Errorf("builder.tar holds %d bytes, and the manifest states %d in %d chunks", information.Size(), size, len(chunkHashes))
	}
	for number, expected := range chunkHashes {
		hash := sha256.New()
		if _, err := io.CopyN(hash, archive, chunkSize); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != expected {
			return fmt.Errorf("chunk %d of builder.tar differs from the manifest's", number)
		}
	}
	if err := run("podman", "import", "-q", "--change", "ENV PATH=/usr/local/bin:/usr/sbin:/usr/bin", "builder.tar", "localhost/source-builder"); err != nil {
		return err
	}
	// Each stage's build context is the working directory, which the archive would enlarge.
	return os.Remove("builder.tar")
}

// memberPosition returns where the value of the key starts in the JSON object that starts at document[start].
func memberPosition(document string, start int, key string) (int, bool) {
	entries, ok := commands.ObjectEntries(document, start)
	if !ok {
		return 0, false
	}
	return commands.EntryStart(entries, key)
}

// integerMember is memberPosition's value as an integer.
func integerMember(document string, start int, key string) (int, bool) {
	position, ok := memberPosition(document, start, key)
	if !ok {
		return 0, false
	}
	scalar, isScalar := commands.ReadScalar(document, position)
	value, ok := commands.ParseInteger(scalar.Text)
	return value, ok && isScalar
}
