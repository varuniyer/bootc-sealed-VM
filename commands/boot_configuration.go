package commands

import (
	"slices"
	"strings"
)

// These constants hold the user and group numbers that /etc/confined.json gives these services, each
// of which receives its own secrets.
const (
	solomailUser = 2002
	gologdbUser  = 2004
)

// tailscaleAuthKey is the path where BootConfiguration writes the auth key for TailscaleUp.
const tailscaleAuthKey = "/run/boot-configuration/tailscale-auth-key"

// BootConfiguration stores the pending secrets in the secret store, stateDirectory, and copies each
// service's secrets into its directory under /run.
func BootConfiguration(stateDirectory string) bool {
	keys, ok := listParameterKeys()
	if !ok {
		return false
	}
	// The vm-resources commands remove pending-secrets from Parameter Store once a boot has stored
	// it, so each boot stores the pending secrets and reads them from the secret store. A key that
	// pending-secrets lacks keeps its stored value.
	if slices.Contains(keys, "pending-secrets") {
		pending, ok := readParameterValue("pending-secrets")
		if !ok || !StorePendingSecrets(stateDirectory, pending) || !syncDirectory(stateDirectory) {
			return false
		}
	}
	// The command that rebooted the VM waits on the console for its token, and then removes the
	// pending secrets from Parameter Store.
	if fileExists(stateDirectory + "/boot-request") {
		bootRequest, ok := readFile(stateDirectory + "/boot-request")
		if !ok || !writeStdout("stored boot request "+strings.TrimRight(bootRequest, "\n")+"\n") {
			return false
		}
	}

	for _, directory := range []string{"/run/david", "/run/solomail", "/run/gologdb"} {
		if !createDirectoryTree(directory) {
			logLine("Making " + directory + " failed.")
			return false
		}
	}
	// giveSecret copies the secret of the secret store to destination, which only owner reads.
	giveSecret := func(secret string, owner int, destination string) bool {
		contents, ok := readFile(stateDirectory + "/" + secret)
		ok = ok && installSecretFile(destination, contents, owner)
		if !ok {
			logLine("Copying the secret " + secret + " to " + destination + " failed.")
		}
		return ok
	}
	// 2003 is david's user and group number.
	if !(giveSecret("david-password-hash", 2003, "/run/david/password-hash") &&
		giveSecret("mail-password-hash", solomailUser, "/run/solomail/password-hash") &&
		giveSecret("relay-password", solomailUser, "/run/solomail/relay-password") &&
		giveSecret("dkim-key", solomailUser, "/run/solomail/dkim-key.pem") &&
		giveSecret("desec-token", solomailUser, "/run/solomail/desec-token") &&
		giveSecret("gologdb-admin-password-hash", gologdbUser, "/run/gologdb/admin-password-hash")) {
		return false
	}
	// TailscaleUp needs the key only until the VM has joined, so a boot without one goes on.
	return !fileExists(stateDirectory+"/tailscale-auth-key") || giveSecret("tailscale-auth-key", 0, tailscaleAuthKey)
}
