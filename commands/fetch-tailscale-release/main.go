// Command fetch-tailscale-release unpacks the newest stable arm64 release of Tailscale to /tailscale. It accepts the
// archive only under a signing key that a root key in /distsign-roots.pem signed (Tailscale's distsign).
package main

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"commands"
	"commands/execute"
	"commands/fetch"
)

const (
	workspace        = "/tmp"
	installDirectory = "/tailscale"
	packagesURL      = "https://pkgs.tailscale.com"
)

// ed25519Prefix makes a raw Ed25519 key the SubjectPublicKeyInfo that openssl reads.
var ed25519Prefix = []byte{0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00}

// verifyUnderAnyKey succeeds when one key of the PEM bundle, whose lines each hold a raw Ed25519 key, signed the
// file with the signature.
func verifyUnderAnyKey(bundle, file, signature string) error {
	keys, err := os.ReadFile(bundle)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(keys), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-----") {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			return fmt.Errorf("%s holds a line that fails to decode as a key: %w", bundle, err)
		}
		der := filepath.Join(workspace, "key.der")
		if err := os.WriteFile(der, append(ed25519Prefix[:len(ed25519Prefix):len(ed25519Prefix)], key...), 0o644); err != nil {
			return err
		}
		verify := exec.Command("openssl", "pkeyutl", "-verify", "-pubin", "-keyform", "DER", "-inkey", der, "-rawin", "-in", file, "-sigfile", signature)
		// openssl prints a failure for each key that fails the check, so both streams are discarded.
		verify.Stdout, verify.Stderr = io.Discard, io.Discard
		if err := execute.Run(verify); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%s holds only keys that fail to verify %s", bundle, file)
}

func fetchRelease() error {
	answer, err := fetch.Text(packagesURL + "/stable/?mode=json")
	if err != nil {
		return err
	}
	version, ok := commands.MemberText(answer, "TarballsVersion")
	if !ok {
		return errors.New("Tailscale's answer lacks TarballsVersion")
	}
	version = strings.TrimRight(version, "\n")
	// 1.106 is the first release whose handshake adds ML-KEM-768.
	parts := regexp.MustCompile(`\A([0-9]+)\.([0-9]+)\.[0-9]+\z`).FindStringSubmatch(version)
	var major, minor int
	if parts != nil {
		var majorError, minorError error
		major, majorError = strconv.Atoi(parts[1])
		minor, minorError = strconv.Atoi(parts[2])
		if errors.Join(majorError, minorError) != nil {
			parts = nil
		}
	}
	if parts == nil || major < 1 || major == 1 && minor < 106 {
		return fmt.Errorf("Tailscale %s must be a release from 1.106 on", version)
	}
	name := "tailscale_" + version + "_arm64"
	keysURL, archiveURL := packagesURL+"/distsign.pub", packagesURL+"/stable/"+name+".tgz"
	if err := fetch.ToDirectory(workspace, keysURL, keysURL+".sig", archiveURL, archiveURL+".sig"); err != nil {
		return err
	}
	signingKeys := filepath.Join(workspace, path.Base(keysURL))
	if err := verifyUnderAnyKey("/distsign-roots.pem", signingKeys, signingKeys+".sig"); err != nil {
		return err
	}
	archive := filepath.Join(workspace, path.Base(archiveURL))
	// A file's signature covers its BLAKE2s-256 digest and then its length in 8 little-endian bytes.
	digest, err := execute.Output(exec.Command("openssl", "dgst", "-blake2s256", "-binary", archive))
	if err != nil {
		return err
	}
	status, err := os.Stat(archive)
	if err != nil {
		return err
	}
	message := filepath.Join(workspace, "message")
	if err := os.WriteFile(message, binary.LittleEndian.AppendUint64([]byte(digest), uint64(status.Size())), 0o644); err != nil {
		return err
	}
	if err := verifyUnderAnyKey(signingKeys, message, archive+".sig"); err != nil {
		return err
	}
	// The signature covers only the contents, so the archive's directory ties them to the version.
	if err := os.Mkdir(installDirectory, 0o755); err != nil {
		return err
	}
	return execute.Run(exec.Command("tar", "-xzf", archive, "-C", installDirectory, "--strip-components=1", "--no-same-owner", name+"/tailscaled", name+"/tailscale"))
}

func main() {
	if err := fetchRelease(); err != nil {
		os.Stderr.WriteString("fetch-tailscale-release: " + err.Error() + "\n")
		os.Exit(1)
	}
}
