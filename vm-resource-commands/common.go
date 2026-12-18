package resources

import (
	"slices"
	"strings"
	"vm-resources/awsconfig"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/settings"
)

// loadSettingsAndAWS reads settings.json from the repository root, where every command runs, and
// loads the AWS configuration.
func loadSettingsAndAWS() (settings.Settings, string) {
	deploymentSettings, failure := settings.Load("settings.json")
	if failure != "" {
		return deploymentSettings, failure
	}
	_, failure = awsconfig.Configure()
	return deploymentSettings, failure
}

// valueOf returns the value of key's first pair in pairs, and false when no pair has key.
func valueOf(pairs []machine.KeyValue, key string) (string, bool) {
	for i := 0; i < len(pairs); i++ {
		if pairs[i].Key == key {
			return pairs[i].Value, true
		}
	}
	return "", false
}

// valueOrEmpty returns the value of key in pairs, and the empty text while pairs lacks key, which
// every caller compares with another value, where a missing one reads as a difference.
func valueOrEmpty(pairs []machine.KeyValue, key string) string {
	value, _ := valueOf(pairs, key)
	return value
}

// putIfChanged writes plain parameters in key order when their values differ from existing, the
// parameters that the caller read. It reports whether any write succeeded, including before a failure.
func putIfChanged(path string, existing, values []machine.KeyValue) (bool, string) {
	slices.SortStableFunc(values, machine.CompareKeys)
	written := false
	for _, value := range values {
		if value.Value != valueOrEmpty(existing, value.Key) {
			if failure := parameters.Put(path, value.Key, value.Value, false, false); failure != "" {
				return written, failure
			}
			written = true
		}
	}
	return written, ""
}

// tunnelNameOf returns the name under which WireGuard peers reach the VM, which the tunnel CA's name
// constraint admits alone.
func tunnelNameOf(domain string) string {
	return "vm." + domain
}

// mailNameOf returns the name of the domain's mail server, which the MX records name.
func mailNameOf(domain string) string {
	return "mail." + domain
}

// tlsaNameOf returns the name of the TLSA record that pins the key of Stalwart's certificate for
// SMTP on port 25.
func tlsaNameOf(domain string) string {
	return "_25._tcp." + mailNameOf(domain)
}

// aliasDomainValues returns the website-alias-domains and mail-alias-domains values. Parameter
// Store rejects an empty value, so an empty mail list is stored as ",", which the VM's
// stalwart-plan command splits at commas and spaces.
func aliasDomainValues(websiteAliasDomains []string, mailAliasDomains []string) (string, string) {
	mail := strings.Join(mailAliasDomains, ", ")
	if mail == "" {
		mail = ","
	}
	return strings.Join(websiteAliasDomains, ", "), mail
}
