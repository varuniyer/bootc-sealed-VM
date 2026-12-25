// Package settings reads settings.json, which holds every deployment setting and every name the
// scripts and the stack share.
package settings

import (
	"commands"
	"slices"
	"strconv"
	"strings"
	"vm-resources/machine"
)

// Settings takes settings.json's keys, which the build reads too.
type Settings struct {
	Region                                    string
	VMInstanceType                            string
	VMBootVolumeSize                          int
	BuildInstanceType                         string
	PublisherInstanceType                     string
	TestInstanceType                          string
	BuildFedoraRelease                        int
	Domain                                    string
	ACMEEmail                                 string
	WebsiteAliasDomains                       []string
	MailUser                                  string
	MailAliasDomains                          []string
	MTASTSMode                                string
	MTASTSMaxAge                              int
	WebsiteRepository                         string
	ConfinedRepository                        string
	DavidRepository                           string
	SolomailRepository                        string
	GologdbRepository                         string
	PHCClockSyncRepository                    string
	ErofsVerityImageRepository                string
	SignedGoBuildRepository                   string
	GologdbGOMEMLIMIT                         int
	GologdbRequestSemaphoreBytes              int
	GologdbReplySemaphoreBytes                int
	SolomailGOMEMLIMIT                        int
	SolomailLargeMessageCount                 int
	VMAMIName                                 string
	Repository                                string
	GitHubRepository                          string
	GitHubTokenParameter                      string
	SecurebootKey                             string
	PCRKey                                    string
	ImageKey                                  string
	RPMCacheKey                               string
	BuilderKey                                string
	BuildInstanceName                         string
	BuildLog                                  string
	PublisherLog                              string
	TestInstanceName                          string
	PublisherInstanceName                     string
	BuildParameterPath                        string
	BuilderDigestParameter                    string
	ReleaseTestDomain                         *string
	ReleaseTestTailscaleKeyParameter          string
	ReleaseTestEphemeralTailscaleKeyParameter string
	VMParameterPath                           string
}

// CodeCommitRepositories returns the names of the CodeCommit repositories whose main each build clones.
func (s Settings) CodeCommitRepositories() []string {
	return []string{s.Repository, s.WebsiteRepository, s.ConfinedRepository, s.DavidRepository, s.SolomailRepository, s.GologdbRepository, s.PHCClockSyncRepository, s.ErofsVerityImageRepository, s.SignedGoBuildRepository}
}

// jsonType names the type of the JSON value that starts with c.
func jsonType(c byte) string {
	if c == '"' {
		return "string"
	}
	if c == '[' {
		return "array"
	}
	if c == '{' {
		return "object"
	}
	if c == 't' || c == 'f' {
		return "bool"
	}
	if c == 'n' {
		return "null"
	}
	return "number"
}

// readText returns the string at s[i] for key. A null leaves the setting at previous.
func readText(s string, i int, key string, previous string) (string, string) {
	if s[i] == 'n' {
		return previous, ""
	}
	text, ok := commands.StringAt(s, i)
	if !ok {
		return previous, key + " takes a string, and its value has the JSON type " + jsonType(s[i])
	}
	return text, ""
}

// readInteger returns the integer that the number at s[i] writes for key. A null leaves the
// setting at previous.
func readInteger(s string, i int, key string, previous int) (int, string) {
	if s[i] == 'n' {
		return previous, ""
	}
	if jsonType(s[i]) != "number" {
		return previous, key + " takes a number, and its value has the JSON type " + jsonType(s[i])
	}
	number, _ := commands.ReadScalar(s, i)
	value, ok := commands.ParseInteger(number.Text)
	if !ok {
		return previous, key + " is no integer from 0 to 999999999999999999"
	}
	return value, ""
}

// readList returns the strings of the array at s[i] for key and whether the setting holds a list.
// A null removes the list, and a null item reads as an empty string.
func readList(s string, i int, key string) ([]string, bool, string) {
	var items []string
	if s[i] == 'n' {
		return items, false, ""
	}
	starts, ok := commands.ItemStarts(s, i)
	if !ok {
		return items, false, key + " takes an array, and its value has the JSON type " + jsonType(s[i])
	}
	items = []string{}
	for _, start := range starts {
		item, failure := readText(s, start, key+"'s item", "")
		if failure != "" {
			return items, false, failure
		}
		items = append(items, item)
	}
	return items, true, ""
}

// textFailure names key when its string is missing or empty.
func textFailure(key string, value string) string {
	if value == "" {
		return key + " is missing or empty"
	}
	return ""
}

// countFailure names key when its number is missing or below 1.
func countFailure(key string, value int) string {
	if value < 1 {
		return key + " is missing or below 1"
	}
	return ""
}

// listFailure names key when its list is missing or holds an empty or a repeated item.
func listFailure(key string, items []string, present bool) string {
	if !present {
		return key + " is missing"
	}
	for i, item := range items {
		if item == "" {
			return key + " holds an empty item"
		}
		if slices.Contains(items[:i], item) {
			return key + " holds " + strconv.Quote(item) + " twice"
		}
	}
	return ""
}

// Load reads the settings file at path. It rejects an unknown key, a missing key other than RELEASE_TEST_DOMAIN, an empty string,
// a number below 1, an empty or repeated list item, an MTA-STS mode outside RFC 8461, and an empty
// WEBSITE_ALIAS_DOMAINS, whose domains are the address of the Caddyfile's redirect site.
func Load(path string) (Settings, string) {
	var settings Settings
	content, ok := machine.ReadFile(path)
	if !ok {
		return settings, path + " cannot be read"
	}
	start, ok := commands.DocumentStart(content)
	if !ok {
		return settings, path + ": the text is no JSON value, or content follows the settings object"
	}
	// A null in place of the object, as in place of a setting, sets nothing.
	entries, ok := commands.ObjectEntries(content, start)
	if !ok {
		return settings, path + ": the settings take an object, and the file holds the JSON type " + jsonType(content[start])
	}
	hasWebsiteAliasDomains := false
	hasMailAliasDomains := false
	for _, entry := range entries {
		key := entry.Key
		at := entry.Start
		failure := ""
		switch key {
		case "REGION":
			settings.Region, failure = readText(content, at, key, settings.Region)
		case "VM_INSTANCE_TYPE":
			settings.VMInstanceType, failure = readText(content, at, key, settings.VMInstanceType)
		case "VM_BOOT_VOLUME_SIZE":
			settings.VMBootVolumeSize, failure = readInteger(content, at, key, settings.VMBootVolumeSize)
		case "PUBLISHER_INSTANCE_TYPE":
			settings.PublisherInstanceType, failure = readText(content, at, key, settings.PublisherInstanceType)
		case "BUILD_INSTANCE_TYPE":
			settings.BuildInstanceType, failure = readText(content, at, key, settings.BuildInstanceType)
		case "TEST_INSTANCE_TYPE":
			settings.TestInstanceType, failure = readText(content, at, key, settings.TestInstanceType)
		case "BUILD_FEDORA_RELEASE":
			settings.BuildFedoraRelease, failure = readInteger(content, at, key, settings.BuildFedoraRelease)
		case "DOMAIN":
			settings.Domain, failure = readText(content, at, key, settings.Domain)
		case "ACME_EMAIL":
			settings.ACMEEmail, failure = readText(content, at, key, settings.ACMEEmail)
		case "WEBSITE_ALIAS_DOMAINS":
			settings.WebsiteAliasDomains, hasWebsiteAliasDomains, failure = readList(content, at, key)
		case "MAIL_USER":
			settings.MailUser, failure = readText(content, at, key, settings.MailUser)
		case "MAIL_ALIAS_DOMAINS":
			settings.MailAliasDomains, hasMailAliasDomains, failure = readList(content, at, key)
		case "MTA_STS_MODE":
			settings.MTASTSMode, failure = readText(content, at, key, settings.MTASTSMode)
		case "GOLOGDB_GOMEMLIMIT":
			settings.GologdbGOMEMLIMIT, failure = readInteger(content, at, key, settings.GologdbGOMEMLIMIT)
		case "GOLOGDB_REQUEST_SEMAPHORE_BYTES":
			settings.GologdbRequestSemaphoreBytes, failure = readInteger(content, at, key, settings.GologdbRequestSemaphoreBytes)
		case "GOLOGDB_REPLY_SEMAPHORE_BYTES":
			settings.GologdbReplySemaphoreBytes, failure = readInteger(content, at, key, settings.GologdbReplySemaphoreBytes)
		case "SOLOMAIL_GOMEMLIMIT":
			settings.SolomailGOMEMLIMIT, failure = readInteger(content, at, key, settings.SolomailGOMEMLIMIT)
		case "SOLOMAIL_LARGE_MESSAGE_COUNT":
			settings.SolomailLargeMessageCount, failure = readInteger(content, at, key, settings.SolomailLargeMessageCount)
		case "MTA_STS_MAX_AGE":
			settings.MTASTSMaxAge, failure = readInteger(content, at, key, settings.MTASTSMaxAge)
		case "WEBSITE_REPOSITORY":
			settings.WebsiteRepository, failure = readText(content, at, key, settings.WebsiteRepository)
		case "CONFINED_REPOSITORY":
			settings.ConfinedRepository, failure = readText(content, at, key, settings.ConfinedRepository)
		case "DAVID_REPOSITORY":
			settings.DavidRepository, failure = readText(content, at, key, settings.DavidRepository)
		case "SOLOMAIL_REPOSITORY":
			settings.SolomailRepository, failure = readText(content, at, key, settings.SolomailRepository)
		case "GOLOGDB_REPOSITORY":
			settings.GologdbRepository, failure = readText(content, at, key, settings.GologdbRepository)
		case "PHC_CLOCK_SYNC_REPOSITORY":
			settings.PHCClockSyncRepository, failure = readText(content, at, key, settings.PHCClockSyncRepository)
		case "EROFS_VERITY_IMAGE_REPOSITORY":
			settings.ErofsVerityImageRepository, failure = readText(content, at, key, settings.ErofsVerityImageRepository)
		case "SIGNED_GO_BUILD_REPOSITORY":
			settings.SignedGoBuildRepository, failure = readText(content, at, key, settings.SignedGoBuildRepository)
		case "VM_AMI_NAME":
			settings.VMAMIName, failure = readText(content, at, key, settings.VMAMIName)
		case "REPOSITORY":
			settings.Repository, failure = readText(content, at, key, settings.Repository)
		case "GITHUB_REPOSITORY":
			settings.GitHubRepository, failure = readText(content, at, key, settings.GitHubRepository)
		case "GITHUB_TOKEN_PARAMETER":
			settings.GitHubTokenParameter, failure = readText(content, at, key, settings.GitHubTokenParameter)
		case "SECUREBOOT_KEY":
			settings.SecurebootKey, failure = readText(content, at, key, settings.SecurebootKey)
		case "PCR_KEY":
			settings.PCRKey, failure = readText(content, at, key, settings.PCRKey)
		case "IMAGE_KEY":
			settings.ImageKey, failure = readText(content, at, key, settings.ImageKey)
		case "RPM_CACHE_KEY":
			settings.RPMCacheKey, failure = readText(content, at, key, settings.RPMCacheKey)
		case "BUILDER_KEY":
			settings.BuilderKey, failure = readText(content, at, key, settings.BuilderKey)
		case "BUILD_INSTANCE_NAME":
			settings.BuildInstanceName, failure = readText(content, at, key, settings.BuildInstanceName)
		case "PUBLISHER_INSTANCE_NAME":
			settings.PublisherInstanceName, failure = readText(content, at, key, settings.PublisherInstanceName)
		case "TEST_INSTANCE_NAME":
			settings.TestInstanceName, failure = readText(content, at, key, settings.TestInstanceName)
		case "PUBLISHER_LOG":
			settings.PublisherLog, failure = readText(content, at, key, settings.PublisherLog)
		case "BUILD_LOG":
			settings.BuildLog, failure = readText(content, at, key, settings.BuildLog)
		case "BUILDER_DIGEST_PARAMETER":
			settings.BuilderDigestParameter, failure = readText(content, at, key, settings.BuilderDigestParameter)
		case "RELEASE_TEST_DOMAIN":
			// Load accepts a file without this setting, so that the commands before provision run while the operator
			// chooses the domain.
			var domain string
			if domain, failure = readText(content, at, key, ""); failure == "" {
				failure = textFailure(key, domain)
				settings.ReleaseTestDomain = &domain
			}
		case "RELEASE_TEST_TAILSCALE_KEY_PARAMETER":
			settings.ReleaseTestTailscaleKeyParameter, failure = readText(content, at, key, settings.ReleaseTestTailscaleKeyParameter)
		case "RELEASE_TEST_EPHEMERAL_TAILSCALE_KEY_PARAMETER":
			settings.ReleaseTestEphemeralTailscaleKeyParameter, failure = readText(content, at, key, settings.ReleaseTestEphemeralTailscaleKeyParameter)
		case "BUILD_PARAMETER_PATH":
			settings.BuildParameterPath, failure = readText(content, at, key, settings.BuildParameterPath)
		case "VM_PARAMETER_PATH":
			settings.VMParameterPath, failure = readText(content, at, key, settings.VMParameterPath)
		default:
			failure = strconv.Quote(key) + " is an unknown setting"
		}
		if failure != "" {
			return Settings{}, path + ": " + failure
		}
	}
	// The checks run in the order of the fields, and the first failure is the one reported.
	for _, failure := range []string{
		textFailure("REGION", settings.Region),
		textFailure("VM_INSTANCE_TYPE", settings.VMInstanceType),
		countFailure("VM_BOOT_VOLUME_SIZE", settings.VMBootVolumeSize),
		textFailure("PUBLISHER_INSTANCE_TYPE", settings.PublisherInstanceType),
		textFailure("BUILD_INSTANCE_TYPE", settings.BuildInstanceType),
		textFailure("TEST_INSTANCE_TYPE", settings.TestInstanceType),
		countFailure("BUILD_FEDORA_RELEASE", settings.BuildFedoraRelease),
		textFailure("DOMAIN", settings.Domain),
		textFailure("ACME_EMAIL", settings.ACMEEmail),
		listFailure("WEBSITE_ALIAS_DOMAINS", settings.WebsiteAliasDomains, hasWebsiteAliasDomains),
		textFailure("MAIL_USER", settings.MailUser),
		listFailure("MAIL_ALIAS_DOMAINS", settings.MailAliasDomains, hasMailAliasDomains),
		textFailure("MTA_STS_MODE", settings.MTASTSMode),
		countFailure("MTA_STS_MAX_AGE", settings.MTASTSMaxAge),
		countFailure("GOLOGDB_GOMEMLIMIT", settings.GologdbGOMEMLIMIT),
		countFailure("GOLOGDB_REQUEST_SEMAPHORE_BYTES", settings.GologdbRequestSemaphoreBytes),
		countFailure("GOLOGDB_REPLY_SEMAPHORE_BYTES", settings.GologdbReplySemaphoreBytes),
		countFailure("SOLOMAIL_GOMEMLIMIT", settings.SolomailGOMEMLIMIT),
		countFailure("SOLOMAIL_LARGE_MESSAGE_COUNT", settings.SolomailLargeMessageCount),
		textFailure("WEBSITE_REPOSITORY", settings.WebsiteRepository),
		textFailure("CONFINED_REPOSITORY", settings.ConfinedRepository),
		textFailure("DAVID_REPOSITORY", settings.DavidRepository),
		textFailure("SOLOMAIL_REPOSITORY", settings.SolomailRepository),
		textFailure("GOLOGDB_REPOSITORY", settings.GologdbRepository),
		textFailure("PHC_CLOCK_SYNC_REPOSITORY", settings.PHCClockSyncRepository),
		textFailure("EROFS_VERITY_IMAGE_REPOSITORY", settings.ErofsVerityImageRepository),
		textFailure("SIGNED_GO_BUILD_REPOSITORY", settings.SignedGoBuildRepository),
		textFailure("VM_AMI_NAME", settings.VMAMIName),
		textFailure("REPOSITORY", settings.Repository),
		textFailure("GITHUB_REPOSITORY", settings.GitHubRepository),
		textFailure("GITHUB_TOKEN_PARAMETER", settings.GitHubTokenParameter),
		textFailure("SECUREBOOT_KEY", settings.SecurebootKey),
		textFailure("PCR_KEY", settings.PCRKey),
		textFailure("IMAGE_KEY", settings.ImageKey),
		textFailure("RPM_CACHE_KEY", settings.RPMCacheKey),
		textFailure("BUILDER_KEY", settings.BuilderKey),
		textFailure("BUILD_INSTANCE_NAME", settings.BuildInstanceName),
		textFailure("PUBLISHER_INSTANCE_NAME", settings.PublisherInstanceName),
		textFailure("TEST_INSTANCE_NAME", settings.TestInstanceName),
		textFailure("PUBLISHER_LOG", settings.PublisherLog),
		textFailure("BUILD_LOG", settings.BuildLog),
		textFailure("BUILDER_DIGEST_PARAMETER", settings.BuilderDigestParameter),
		textFailure("BUILD_PARAMETER_PATH", settings.BuildParameterPath),
		textFailure("RELEASE_TEST_TAILSCALE_KEY_PARAMETER", settings.ReleaseTestTailscaleKeyParameter),
		textFailure("RELEASE_TEST_EPHEMERAL_TAILSCALE_KEY_PARAMETER", settings.ReleaseTestEphemeralTailscaleKeyParameter),
		textFailure("VM_PARAMETER_PATH", settings.VMParameterPath),
	} {
		if failure != "" {
			return Settings{}, path + ": " + failure
		}
	}
	// The stack grants the VM's role the VM's path, so neither path may start with the other.
	build := settings.BuildParameterPath
	vm := settings.VMParameterPath
	if strings.HasPrefix(vm, build) || strings.HasPrefix(build, vm) {
		return Settings{}, path + ": one of BUILD_PARAMETER_PATH and VM_PARAMETER_PATH starts with the other, so a key under one is also a key under the other"
	}
	if len(settings.WebsiteAliasDomains) == 0 {
		return Settings{}, path + ": WEBSITE_ALIAS_DOMAINS is empty, and the Caddyfile's redirect site takes at least one domain"
	}
	mode := settings.MTASTSMode
	if mode != "enforce" && mode != "testing" && mode != "none" {
		return Settings{}, path + ": MTA_STS_MODE is " + strconv.Quote(mode) + ", and RFC 8461 defines enforce, testing, and none"
	}
	if settings.MTASTSMaxAge > 31557600 {
		return Settings{}, path + ": MTA_STS_MAX_AGE is over the 31557600 seconds that RFC 8461 allows"
	}
	return settings, ""
}
