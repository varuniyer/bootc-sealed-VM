package commands

import (
	"regexp"
	"strings"
)

// ValuePattern returns the extended regular expression of the values of the type, and false for a type
// that MatchingValue does not know.
func ValuePattern(kind string) (string, bool) {
	hostname := "[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+"
	hostnames := hostname + "(, " + hostname + ")*"
	switch kind {
	case "hostname":
		return hostname, true
	case "email-address":
		return "[A-Za-z0-9._+-]+@" + hostname, true
	case "hostname-list":
		return hostnames, true
	case "mail-alias-domains":
		return ",|" + hostnames, true
	case "mta-sts-policy":
		return "version: STSv1\nmode: (enforce|testing|none)\nmx: " + hostname + "\nmax_age: [0-9]+", true
	}
	return "", false
}

// MatchingValue returns sourceText as bash's command substitution gives it, and whether that value
// matches the whole of the type's pattern, which ValuePattern returns.
func MatchingValue(kind string, sourceText string) (string, bool) {
	// Bash's command substitution drops NUL bytes and the newlines that end the text.
	value := strings.TrimRight(strings.ReplaceAll(sourceText, "\x00", ""), "\n")
	pattern, known := ValuePattern(kind)
	return value, known && regexp.MustCompile(`\A(?:`+pattern+`)\z`).MatchString(value)
}
