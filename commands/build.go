package commands

import (
	"regexp"
	"strconv"
	"strings"
)

// Settings returns each member of document, the JSON object of settings.json, as text: a string as it is, an integer
// from 0 to 999999999999999999 in decimal digits, and an array of strings joined by ", ".
func Settings(document string) (map[string]string, bool) {
	start, ok := DocumentStart(document)
	if !ok {
		return nil, false
	}
	entries, ok := ReadEntries(document, start)
	if !ok {
		return nil, false
	}
	members := map[string]string{}
	for _, entry := range entries {
		var value string
		// A setting's name is uppercase letters, digits, and underscores, and begins with a letter.
		valid := regexp.MustCompile(`\A[A-Z][A-Z0-9_]*\z`).MatchString(entry.Key)
		if byteAt(document, entry.Start) == '[' {
			items, ok := ItemStarts(document, entry.Start)
			valid = valid && ok
			var texts []string
			for _, itemStart := range items {
				if !valid {
					break
				}
				var item string
				item, valid = StringAt(document, itemStart)
				texts = append(texts, item)
			}
			value = strings.Join(texts, ", ")
		} else if scalar, ok := ReadScalar(document, entry.Start); ok && scalar.Kind == '0' {
			n, ok := ParseInteger(scalar.Text)
			valid = valid && ok
			value = strconv.Itoa(n)
		} else {
			var ok bool
			value, ok = StringAt(document, entry.Start)
			valid = valid && ok
		}
		if !valid {
			return nil, false
		}
		members[entry.Key] = value
	}
	return members, true
}

// FillSettings returns configuration, a JSON text, with each ${NAME} in it replaced by the setting NAME of the
// document settings, escaped for the string that holds it. It fails on a name that the settings lack.
func FillSettings(configuration string, settings string) (string, bool) {
	members, ok := Settings(settings)
	if !ok {
		return "", false
	}
	filled := regexp.MustCompile(`\$\{([A-Z0-9_]*)\}`).ReplaceAllStringFunc(configuration, func(placeholder string) string {
		value, found := members[placeholder[2:len(placeholder)-1]]
		ok = ok && found
		quoted := AppendQuoted(nil, value)
		return string(quoted[1 : len(quoted)-1])
	})
	return filled, ok
}

// MemberText returns the text of key's last member in document, a JSON object, on a line of its
// own, and fails when that member is no string.
func MemberText(document string, key string) (string, bool) {
	start, ok := DocumentStart(document)
	if !ok {
		return "", false
	}
	text, ok := memberText(document, start, key)
	return text + "\n", ok
}

// NewestKernel returns latest_stable's version in releases, kernel.org's releases.json.
func NewestKernel(releases string) (string, bool) {
	start, ok := DocumentStart(releases)
	if !ok {
		return "", false
	}
	latest, ok := memberValue(releases, start, "latest_stable")
	if !ok {
		return "", false
	}
	return memberText(releases, latest, "version")
}
