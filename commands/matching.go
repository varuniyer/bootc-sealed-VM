package commands

import (
	"regexp"
	"strings"
)

// ValuePattern returns the Go regular expression for the pattern that patternName names, and false for an
// unknown pattern name.
func ValuePattern(patternName string) (string, bool) {
	hostname := "[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+"
	hostnames := hostname + "(, " + hostname + ")*"
	switch patternName {
	case "hostname":
		return hostname, true
	case "email-address":
		return "[A-Za-z0-9._+-]+@" + hostname, true
	case "hostname-list":
		return hostnames, true
	case "mail-alias-domains":
		return ",|" + hostnames, true
	case "access-key-id":
		return "[A-Z0-9]{16,128}", true
	}
	return "", false
}

// MatchingValue returns sourceText as bash's command substitution gives it, and whether the
// pattern from ValuePattern matches the whole value.
func MatchingValue(pattern string, sourceText string) (string, bool) {
	// Bash's command substitution drops NUL bytes and the newlines that end the text.
	value := strings.TrimRight(strings.ReplaceAll(sourceText, "\x00", ""), "\n")
	return value, regexp.MustCompile(`\A(?:` + pattern + `)\z`).MatchString(value)
}

// SplitDomains returns the domains of an alias-domains parameter, none for the "," that stands for
// an empty list.
func SplitDomains(value string) []string {
	var domains []string
	for _, part := range strings.Split(value, ",") {
		domain := strings.Trim(part, " \t\n\v\f\r")
		if domain != "" {
			domains = append(domains, domain)
		}
	}
	return domains
}
