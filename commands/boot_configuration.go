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

// PGPPublicKeyFile is the optional PGP public key, by its path in the repository and, after a "/", in the image.
// With it, solomail publishes the key through Web Key Directory at openpgpkey.<DOMAIN>.
const PGPPublicKeyFile = "etc/solomail/pgp-public-key.gpg"

// PublishesPGPKey reports whether the tree at root, a checkout or the image, holds PGPPublicKeyFile, as exists tells.
func PublishesPGPKey(root string, exists func(path string) bool) bool {
	return exists(root + PGPPublicKeyFile)
}

// PGPKeyNameOf returns the DNS name under which the domain's PGP public key is published.
func PGPKeyNameOf(domain string) string {
	return "openpgpkey." + domain
}

// tailscaleAuthKey is the path where BootConfiguration writes the auth key for TailscaleUp.
const tailscaleAuthKey = "/run/boot-configuration/tailscale-auth-key"

// fetchMatchingParameter returns the Parameter Store value of key and fails unless the whole value
// matches the pattern that patternName names. Caddy and mail senders parse the files that hold the value.
func fetchMatchingParameter(key string, patternName string) (string, bool) {
	answer, ok := readParameterValue(key)
	if !ok {
		return "", false
	}
	pattern, _ := ValuePattern(patternName)
	value, ok := MatchingValue(pattern, answer)
	if !ok {
		logLine("The Parameter Store value of " + key + " must match ^(" + pattern + ")$.")
	}
	return value, ok
}

// fetchWord returns the Parameter Store value of key and fails unless it is one run of printable
// characters, so it stays one line of an arguments file.
func fetchWord(key string) (string, bool) {
	answer, ok := readParameterValue(key)
	if !ok {
		return "", false
	}
	value, ok := MatchingValue("[!-~]+", answer)
	if !ok {
		logLine("The parameter " + key + " is not one word.")
	}
	return value, ok
}

// BootConfiguration stores the pending secrets in the secret store, stateDirectory, and writes the
// files that the services read from Parameter Store's values and the secret store.
func BootConfiguration(stateDirectory string, runtimeDirectory string) bool {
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

	domain, ok := fetchMatchingParameter("domain", "hostname")
	if !ok {
		return false
	}
	acmeEmail, ok := fetchMatchingParameter("acme-email", "email-address")
	if !ok {
		return false
	}
	websiteAliasDomains, ok := fetchMatchingParameter("website-alias-domains", "hostname-list")
	if !ok {
		return false
	}
	// An empty list of mail alias domains is stored as ",". Caddy serves the MTA-STS policy under
	// mta-sts.<alias> for each mail alias domain.
	mailAliasDomains, ok := fetchMatchingParameter("mail-alias-domains", "mail-alias-domains")
	if !ok {
		return false
	}
	mtaSTSAliasNames := ""
	recipients := domain
	if mailAliasDomains != "," {
		mtaSTSAliasNames = "mta-sts." + strings.ReplaceAll(mailAliasDomains, ", ", " mta-sts.")
		recipients += ", " + mailAliasDomains
	}
	publishesPGPKey := PublishesPGPKey("/", fileExists)
	// Caddy reads this file with --envfile and fills the Caddyfile's {$VAR} placeholders from it.
	caddyEnvironment := "DOMAIN=" + domain + "\nACME_EMAIL=" + acmeEmail + "\nWEBSITE_ALIAS_DOMAINS=" + strings.ReplaceAll(websiteAliasDomains, ",", " ") + "\nMTA_STS_ALIAS_NAMES=" + mtaSTSAliasNames + "\nOPENPGPKEY_NAME="
	if publishesPGPKey {
		caddyEnvironment += PGPKeyNameOf(domain)
	}
	if !writeFile("/run/caddy/environment", caddyEnvironment+"\n") {
		logLine("Writing /run/caddy/environment failed.")
		return false
	}

	// TS_DEBUG_ENV_FILE in /etc/confined.json names this file for tailscaled. Only the release test VM's instance role
	// selects Let's Encrypt's staging service. Each boot test starts from an empty /var and asks for new certificates
	// of the same names, and production limits how often it issues them for one set of names.
	parameterPath, ok := vmParameterPath()
	if !ok {
		return false
	}
	tailscaledEnvironment := ""
	if parameterPath == ReleaseTestPath {
		tailscaledEnvironment = "TS_DEBUG_ACME_DIRECTORY_URL=https://acme-staging-v02.api.letsencrypt.org/directory\n"
	}
	if !writeFile("/run/tailscaled-environment/environment", tailscaledEnvironment) {
		logLine("Writing /run/tailscaled-environment/environment failed.")
		return false
	}

	// confined appends each line of a service's arguments file to its command as one argument.
	mailUser, ok := fetchWord("mail-user")
	if !ok {
		return false
	}
	dkimSelector, ok := fetchWord("dkim-selector")
	if !ok {
		return false
	}
	relayHost, ok := fetchMatchingParameter("relay-host", "hostname")
	if !ok {
		return false
	}
	relayUsername, ok := fetchMatchingParameter("relay-username", "access-key-id")
	if !ok {
		return false
	}
	mtaSTSMode, ok := fetchWord("mta-sts-mode")
	if !ok {
		return false
	}
	mtaSTSMaxAge, ok := fetchWord("mta-sts-max-age")
	if !ok {
		return false
	}
	solomailArguments := []string{"-hostname", "mail." + domain, "-recipients", recipients, "-user", mailUser, "-relay", relayHost + ":465",
		"-relay-user", relayUsername, "-dkim-domain", domain, "-dkim-selector", dkimSelector,
		"-mta-sts-mode", mtaSTSMode, "-mta-sts-max-age", mtaSTSMaxAge}
	if publishesPGPKey {
		solomailArguments = append(solomailArguments, "-pgp-public-key", "/"+PGPPublicKeyFile)
	}
	for _, file := range []struct {
		name      string
		arguments []string
	}{
		{"david-arguments", []string{"-user", mailUser}},
		{"solomail-arguments", solomailArguments},
	} {
		if !writeFile(runtimeDirectory+"/"+file.name, strings.Join(file.arguments, "\n")+"\n") {
			logLine("Writing " + file.name + " failed.")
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
