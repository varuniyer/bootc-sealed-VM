package resources

import (
	"encoding/hex"
	"unicode/utf8"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/prompt"
)

// requireVM returns the VM's instance ID, and fails while no VM exists.
func (env environment) requireVM() (string, string) {
	vmInstanceID, found, failure := findVM()
	if failure == "" && !found {
		failure = "no VM exists. Run ./vm-resources provision first (see README)"
	}
	return vmInstanceID, failure
}

// changeMailPassword sends the VM a bcrypt hash of the mail password and reboots it, unless the
// VM's Stalwart accepts the password and no hash is pending. bcrypt salts every hash, so a pending
// hash that the password matches stays, and the reboot a stopped run left undone follows.
func (env environment) changeMailPassword() string {
	s := env.settings
	vmInstanceID, failure := env.requireVM()
	if failure != "" {
		return failure
	}
	tunnelName, failure := env.fetchTunnelName()
	if failure != "" {
		return failure
	}
	password, failure := prompt.ReadBcryptPassword("Mail password for " + s.MailUser + "@" + s.Domain)
	if failure != "" {
		return failure
	}
	pending, failure := parameters.FetchPendingSecrets(s.VMParameterPath)
	if failure != "" {
		return failure
	}
	pendingHash, hashPending := valueOf(pending, parameters.MailPasswordHashSecret)
	if !hashPending && machine.MailAccepts(tunnelName, s.MailUser, password) {
		return ""
	}
	hash, hashed, failure := hashMailPasswordUnlessPending(pendingHash, hashPending, password)
	if failure != "" {
		return failure
	}
	if hashed {
		_, failure = parameters.AddPendingSecrets(s.VMParameterPath, []machine.KeyValue{{Key: parameters.MailPasswordHashSecret, Value: hash}})
		if failure != "" {
			return failure
		}
	}
	return env.rebootVM(vmInstanceID)
}

// hashMailPasswordUnlessPending returns a new bcrypt hash of password and true, or false while
// the pending mail-password-hash, which hashPending says exists, matches password. bcrypt salts
// every hash, so a matching hash stays.
func hashMailPasswordUnlessPending(pendingHash string, hashPending bool, password string) (string, bool, string) {
	if hashPending && machine.BcryptMatches(pendingHash, password) {
		return "", false, ""
	}
	hash, ok := machine.BcryptHash(password, 12)
	if !ok {
		return "", false, "bcrypt cannot hash the mail password"
	}
	return hash, true, ""
}

// promptRelayPassword returns the Forward Email relay password, and refuses one under 20 characters.
// relay-password-sha256 records the password's unsalted SHA-256, from which a reader of the
// parameter could find a shorter password by guessing.
func (env environment) promptRelayPassword() (string, string) {
	password, failure := prompt.ReadSecret("Relay password of the Forward Email alias " + env.settings.MailUser + "@" + env.settings.Domain)
	if failure != "" {
		return "", failure
	}
	if utf8.RuneCountInString(password) < 20 {
		return "", "the relay password holds fewer than 20 characters, and Parameter Store records its SHA-256. Generate a longer password for the alias in Forward Email (see README)"
	}
	return password, ""
}

func relayPasswordSHA256Hex(password string) string {
	return hex.EncodeToString(machine.SHA256([]byte(password)))
}

// changeRelayPassword sends the VM the Forward Email relay password and reboots it, unless
// relay-password-sha256 records the password's SHA-256 and no relay password is pending. The VM
// cannot show which password it holds, so the digest follows the pending secret.
func (env environment) changeRelayPassword() string {
	path := env.settings.VMParameterPath
	vmInstanceID, failure := env.requireVM()
	if failure != "" {
		return failure
	}
	// The reboot connects to the tunnel name, so the check precedes the prompt and every write.
	_, failure = env.fetchTunnelName()
	if failure != "" {
		return failure
	}
	password, failure := env.promptRelayPassword()
	if failure != "" {
		return failure
	}
	digest := relayPasswordSHA256Hex(password)
	stored, _, failure := parameters.Fetch(path, parameters.RelayPasswordSHA256)
	if failure != "" {
		return failure
	}
	pending, failure := parameters.FetchPendingSecrets(path)
	if failure != "" {
		return failure
	}
	_, relayPending := valueOf(pending, parameters.RelayPasswordSecret)
	if stored == digest && !relayPending {
		return ""
	}
	_, failure = parameters.AddPendingSecrets(path, []machine.KeyValue{{Key: parameters.RelayPasswordSecret, Value: password}})
	if failure != "" {
		return failure
	}
	_, failure = putIfChanged(path, []machine.KeyValue{{Key: parameters.RelayPasswordSHA256, Value: stored}},
		[]machine.KeyValue{{Key: parameters.RelayPasswordSHA256, Value: digest}})
	if failure != "" {
		return failure
	}
	return env.rebootVM(vmInstanceID)
}
