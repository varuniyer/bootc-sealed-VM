// Package parameters reads and writes the parameters under one Parameter Store path, among them the
// pending secrets that the VM's next boot stores in its secret store.
package parameters

import (
	"commands"
	"slices"
	"strings"
	"vm-resources/machine"
)

// sortByKey sorts pairs in the order of their keys' bytes, keeping the order of equal keys.
func sortByKey(pairs []machine.KeyValue) {
	slices.SortStableFunc(pairs, func(a, b machine.KeyValue) int { return strings.Compare(a.Key, b.Key) })
}

// Two or more places name each of these keys, and Fetch answers a missing one without a failure, so
// each has one spelling here. The names that end in Secret are keys inside PendingSecrets, and the
// last two are keys under the build parameter path.
const (
	MailPasswordHashSecret            = "mail-password-hash"
	RelayPasswordSecret               = "relay-password"
	DesecTokenSecret                  = "desec-token"
	DKIMKeySecret                     = "dkim-key"
	TunnelCAKeySecret                 = "tunnel-ca-key"
	WebPushKeySecret                  = "web-push-key"
	WireguardKeySecret                = "wireguard-key"
	ACMEEmail                         = "acme-email"
	DesecTokenID                      = "desec-token-id"
	DKIMPublicKey                     = "dkim-public-key"
	DKIMSelector                      = "dkim-selector"
	Domain                            = "domain"
	MailAliasDomains                  = "mail-alias-domains"
	MailUser                          = "mail-user"
	MTASTSPolicy                      = "mta-sts-policy"
	PendingSecrets                    = "pending-secrets"
	PostgreSQLExperimentsPasswordHash = "postgresql-experiments-password-hash"
	RelayPasswordSHA256               = "relay-password-sha256"
	TunnelCACertificate               = "tunnel-ca-certificate"
	TunnelName                        = "tunnel-name"
	WebPushPublicKey                  = "web-push-public-key"
	WebsiteAliasDomains               = "website-alias-domains"
	WireguardDevices                  = "wireguard-devices"
	WireguardPublicKey                = "wireguard-public-key"
	BuildInstanceAMIID                = "build-instance-ami-id"
	SecurebootCertificate             = "secureboot-certificate"
)

// Fetch returns the decrypted value of key under path, and false while Parameter Store lacks it.
func Fetch(path string, key string) (string, bool, string) {
	return machine.GetParameter(path + key)
}

// FetchAll returns every parameter under path, decrypted, as its key below path and its value, in
// the order of the keys' bytes. On a failure it returns the pages read before it, unsorted.
func FetchAll(path string) ([]machine.KeyValue, string) {
	var values []machine.KeyValue
	nextToken := ""
	for {
		page, next, failure := machine.GetParametersByPath(path, nextToken)
		if failure != "" {
			return values, failure
		}
		for _, parameter := range page {
			values = append(values, machine.KeyValue{Key: strings.TrimPrefix(parameter.Name, path), Value: parameter.Value})
		}
		if next == "" {
			sortByKey(values)
			return values, ""
		}
		nextToken = next
	}
}

// Put writes value to key under path, as a SecureString when secure is set.
func Put(path string, key string, value string, secure bool, detached bool) string {
	return machine.PutParameter(path+key, value, secure, false, detached)
}

// Delete deletes keys under path, ten at a time, the most DeleteParameters takes. Parameter Store
// skips each key it lacks.
func Delete(path string, keys []string, detached bool) string {
	for len(keys) > 0 {
		count := min(len(keys), 10)
		var names []string
		for _, key := range keys[:count] {
			names = append(names, path+key)
		}
		failure := machine.DeleteParameters(names, detached)
		if failure != "" {
			return failure
		}
		keys = keys[count:]
	}
	return ""
}

// withSecret returns secrets with secret in place of the secret of the same key, or with secret
// added when no secret has its key, and reports whether that changed secrets.
func withSecret(secrets []machine.KeyValue, secret machine.KeyValue) ([]machine.KeyValue, bool) {
	for i := range secrets {
		if secrets[i].Key == secret.Key {
			if secrets[i].Value == secret.Value {
				return secrets, false
			}
			secrets[i] = secret
			return secrets, true
		}
	}
	return append(secrets, secret), true
}

// ParsePendingSecrets returns the secrets that a pending-secrets value holds, in the order of their
// keys' bytes, and fails unless the value is one JSON object of strings. A repeated key keeps its
// last value.
func ParsePendingSecrets(value string) ([]machine.KeyValue, bool) {
	var secrets []machine.KeyValue
	start, ok := commands.DocumentStart(value)
	if !ok {
		return secrets, false
	}
	entries, ok := commands.ReadEntries(value, start)
	if !ok {
		return secrets, false
	}
	for _, entry := range entries {
		secret, isString := commands.StringAt(value, entry.Start)
		if !isString {
			return secrets, false
		}
		secrets, _ = withSecret(secrets, machine.KeyValue{Key: entry.Key, Value: secret})
	}
	sortByKey(secrets)
	return secrets, true
}

// EncodePendingSecrets returns secrets as a JSON object of strings, with the keys in the order of
// their bytes.
func EncodePendingSecrets(secrets []machine.KeyValue) string {
	sorted := slices.Clone(secrets)
	sortByKey(sorted)
	out := []byte{'{'}
	for i, secret := range sorted {
		if i > 0 {
			out = append(out, ',')
		}
		out = commands.AppendQuoted(out, secret.Key)
		out = append(out, ':')
		out = commands.AppendQuoted(out, secret.Value)
	}
	return string(append(out, '}'))
}

// FetchPendingSecrets returns the pending secrets under path, none while the parameter is missing.
func FetchPendingSecrets(path string) ([]machine.KeyValue, string) {
	var none []machine.KeyValue
	value, found, failure := Fetch(path, PendingSecrets)
	if failure != "" || !found {
		return none, failure
	}
	secrets, ok := ParsePendingSecrets(value)
	if !ok {
		return none, "pending-secrets is no JSON object of strings"
	}
	return secrets, ""
}

// AddPendingSecrets adds secrets to the pending secrets under path and reports whether that changed
// them.
func AddPendingSecrets(path string, secrets []machine.KeyValue) (bool, string) {
	updated, failure := FetchPendingSecrets(path)
	if failure != "" {
		return false, failure
	}
	changed := false
	for _, secret := range secrets {
		added := false
		updated, added = withSecret(updated, secret)
		changed = changed || added
	}
	if !changed {
		return false, ""
	}
	return true, Put(path, PendingSecrets, EncodePendingSecrets(updated), true, false)
}
