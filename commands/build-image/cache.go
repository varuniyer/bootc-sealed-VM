package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"slices"
	"strings"
)

// cache is the RPM bucket. It holds the kernel's tree and compiled Go programs, each under an object key that hashes
// what shapes its build and with a signature of the RPM cache key, whose KMS alias signingKey holds.
type cache struct {
	bucket, signingKey string
	entries            []string
}

const (
	entryArchive   = "cache-entry.tar"
	entryStatement = "cache-entry.statement"
	entrySignature = "cache-entry.signature"
	cachePublicKey = "rpm-cache.pub.pem"
)

// openCache writes the cache key's public half, which restore's verification reads.
func (b *build) openCache() (*cache, error) {
	keys, err := capture("aws", "s3api", "list-objects-v2", "--bucket", b.rpmBucket, "--query", "Contents[].Key", "--output", "text")
	if err != nil {
		return nil, err
	}
	signingKey := b.key("RPM_CACHE_KEY")
	return &cache{bucket: b.rpmBucket, signingKey: signingKey, entries: strings.Fields(keys)}, writePublicKey(signingKey, cachePublicKey)
}

func (c *cache) has(entry string) bool { return slices.Contains(c.entries, entry) }

// fileHash returns the SHA-256 of the files' contents one after another and then suffix, in hexadecimal.
func fileHash(suffix string, files ...string) (string, error) {
	hash := sha256.New()
	for _, name := range files {
		file, err := os.Open(name)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(hash, file)
		file.Close()
		if err != nil {
			return "", err
		}
	}
	io.WriteString(hash, suffix)
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func writeStatement(entry string) error {
	archiveHash, err := fileHash("", entryArchive)
	if err != nil {
		return err
	}
	return os.WriteFile(entryStatement, []byte(entry+" "+archiveHash+"\n"), 0o644)
}

// restore extracts the entry's members into the directory, once the signature in the object's metadata verifies.
func (c *cache) restore(entry, directory string, members ...string) error {
	signature, err := capture("aws", "s3api", "get-object", "--bucket", c.bucket, "--key", entry, "--query", "Metadata.signature", "--output", "text", entryArchive)
	if err != nil {
		return err
	}
	if err := os.WriteFile(entrySignature, []byte(signature+"\n"), 0o644); err != nil {
		return err
	}
	if err := writeStatement(entry); err != nil {
		return err
	}
	if err := verifySignature(cachePublicKey, entryStatement, entrySignature); err != nil {
		return err
	}
	return run(append([]string{"tar", "-xf", entryArchive, "-C", directory}, members...)...)
}

func (c *cache) store(entry, directory string) error {
	if err := run("tar", "--zstd", "-C", directory, "-cf", entryArchive, "."); err != nil {
		return err
	}
	if err := writeStatement(entry); err != nil {
		return err
	}
	if err := signWithKMS(c.signingKey, ecdsaSigning, rawMessage, entryStatement, entrySignature); err != nil {
		return err
	}
	signature, err := os.ReadFile(entrySignature)
	if err != nil {
		return err
	}
	// The bucket takes only a write with If-None-Match, so each build only adds entries.
	return run("aws", "s3api", "put-object", "--bucket", c.bucket, "--key", entry, "--body", entryArchive,
		"--metadata", "signature="+strings.TrimSpace(string(signature)), "--if-none-match", "*")
}
