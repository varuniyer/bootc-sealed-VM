// Package signed checks upstream's OpenPGP signatures with gpg and gpgv.
package signed

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"commands/execute"
)

// verify runs gpgv under a keyring of the keys of the armored file, with arguments that name what it checks. gpgv
// succeeds on a revoked or expired key's signature, which verify refuses unless the key expired after signing.
func verify(keys string, arguments ...string) error {
	directory, err := os.MkdirTemp("", "keyring")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	armored, err := os.Open(keys)
	if err != nil {
		return err
	}
	defer armored.Close()
	keyring, err := os.Create(filepath.Join(directory, "keyring.gpg"))
	if err != nil {
		return err
	}
	defer keyring.Close()
	environment := append(os.Environ(), "GNUPGHOME="+directory)
	dearmor := exec.Command("gpg", "--dearmor")
	dearmor.Env = environment
	dearmor.Stdin, dearmor.Stdout = armored, keyring
	if err := execute.Run(dearmor); err != nil {
		return err
	}
	status, err := execute.Output(exec.Command("gpgv", append([]string{"--status-fd", "1", "--keyring", keyring.Name()}, arguments...)...))
	if err != nil {
		return err
	}
	list := exec.Command("gpg", "--batch", "--with-colons", "--show-keys", keys)
	list.Env = environment
	listing, err := execute.Output(list)
	if err != nil {
		return err
	}
	// expiries holds the expiry time of each key and subkey of the keys file that has one.
	expiries := map[string]int64{}
	expiryField := ""
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Split(line, ":")
		switch {
		case len(fields) > 6 && (fields[0] == "pub" || fields[0] == "sub"):
			expiryField = fields[6]
		case len(fields) > 9 && fields[0] == "fpr" && expiryField != "":
			if expiries[fields[9]], err = strconv.ParseInt(expiryField, 10, 64); err != nil {
				return err
			}
		}
	}
	counted, verdict := 0, ""
	for _, line := range strings.Split(status, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "[GNUPG:]" {
			continue
		}
		switch keyword := fields[1]; keyword {
		case "NEWSIG":
			verdict = ""
		case "GOODSIG", "EXPKEYSIG":
			verdict = keyword
		case "REVKEYSIG", "EXPSIG", "BADSIG":
			return errors.New("gpgv reports " + strings.Join(fields[1:], " "))
		case "VALIDSIG":
			// The arguments are the signing key's fingerprint, the date, the time, and last the primary key's fingerprint.
			if len(fields) < 12 {
				return errors.New("gpgv reports a short VALIDSIG")
			}
			signingTime, err := strconv.ParseInt(fields[4], 10, 64)
			if err != nil {
				return err
			}
			if verdict == "" {
				return errors.New("gpgv reports a valid signature of " + fields[2] + " without a verdict")
			}
			if verdict == "EXPKEYSIG" {
				expires, expiring := expiries[fields[2]]
				if primary, found := expiries[fields[len(fields)-1]]; found && (!expiring || primary < expires) {
					expires, expiring = primary, true
				}
				if !expiring || signingTime >= expires {
					return errors.New("the key " + fields[2] + " had expired when it signed")
				}
			}
			counted++
		}
	}
	if counted == 0 {
		return errors.New("gpgv reports zero valid signatures")
	}
	return nil
}

// Detached fails unless the signature file covers the data file under one of the keys.
func Detached(keys, signature, data string) error { return verify(keys, signature, data) }

// Cleartext writes the text of a cleartext-signed file to output, and fails unless one of the keys signed it.
func Cleartext(keys, signedFile, output string) error {
	return verify(keys, "--output", output, signedFile)
}
