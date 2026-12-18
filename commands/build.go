package commands

import (
	"regexp"
	"strconv"
	"strings"
)

// settingName is an uppercase shell variable name.
var settingName = regexp.MustCompile(`\A[A-Z][A-Z0-9_]*\z`)

// integerDigits matches at most as many digits as maxCount has, so strconv.Atoi returns the exact
// value of each match of integerText.
var integerDigits = `[0-9]{1,` + strconv.Itoa(len(strconv.Itoa(maxCount))) + `}`

var integerText = regexp.MustCompile(`\A` + integerDigits + `\z`)

// SettingAssignments returns a bash assignment of each member of settings, the JSON object of
// settings.json, on a line of its own, like REPOSITORY='bootc-sealed-vm'.
func SettingAssignments(settings string) (string, bool) {
	start, ok := DocumentStart(settings)
	if !ok {
		return "", false
	}
	entries, ok := ReadEntries(settings, start)
	if !ok {
		return "", false
	}
	var out strings.Builder
	for _, entry := range entries {
		// A setting is a string's text, a number's decimal digits when it is an integer from 0 to
		// 999999999999999999, or an array of strings joined by ", ".
		var value string
		valid := settingName.MatchString(entry.Key)
		if byteAt(settings, entry.Start) == '[' {
			items, ok := ItemStarts(settings, entry.Start)
			valid = valid && ok
			var texts []string
			for _, itemStart := range items {
				if !valid {
					break
				}
				var item string
				item, valid = StringAt(settings, itemStart)
				texts = append(texts, item)
			}
			value = strings.Join(texts, ", ")
		} else if scalar, ok := ReadScalar(settings, entry.Start); ok && scalar.Kind == '0' {
			n, ok := ParseInteger(scalar.Text)
			valid = valid && ok
			value = strconv.Itoa(n)
		} else {
			var ok bool
			value, ok = StringAt(settings, entry.Start)
			valid = valid && ok
		}
		if !valid {
			return "", false
		}
		out.WriteString(entry.Key + "='" + strings.ReplaceAll(value, "'", `'\''`) + "'\n")
	}
	return out.String(), true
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

// RawhideRelease returns the largest version of the releases in releases, Bodhi's JSON answer, whose
// id_prefix is FEDORA and whose branch is rawhide, on a line of its own. It fails unless each such
// version is a string of 1 to 18 decimal digits.
func RawhideRelease(releases string) (string, bool) {
	start, ok := DocumentStart(releases)
	if !ok {
		return "", false
	}
	list, ok := memberValue(releases, start, "releases")
	if !ok {
		return "", false
	}
	items, ok := ItemStarts(releases, list)
	if !ok {
		return "", false
	}
	largest := 0
	found := false
	for _, item := range items {
		entries, ok := ReadEntries(releases, item)
		if !ok {
			return "", false
		}
		idPrefix, ok1 := entryText(releases, entries, "id_prefix")
		branch, ok2 := entryText(releases, entries, "branch")
		if ok1 && ok2 && idPrefix == "FEDORA" && branch == "rawhide" {
			version, ok := entryText(releases, entries, "version")
			if !ok || !integerText.MatchString(version) {
				return "", false
			}
			n, _ := strconv.Atoi(version)
			if !found || n > largest {
				largest = n
			}
			found = true
		}
	}
	return strconv.Itoa(largest) + "\n", found
}

// entryText returns the text of key's last entry, and fails when no entry has key or its value is
// no string.
func entryText(s string, entries []Entry, key string) (string, bool) {
	start, ok := EntryStart(entries, key)
	if !ok {
		return "", false
	}
	return StringAt(s, start)
}

// PcrPolicyDigest returns the policy digest of policy, the JSON that ukify writes for one PCR
// policy: the pol of the one item of its sha256 member, in uppercase hexadecimal digits.
func PcrPolicyDigest(policy string) (string, bool) {
	start, ok := DocumentStart(policy)
	if !ok {
		return "", false
	}
	bank, ok := memberValue(policy, start, "sha256")
	if !ok {
		return "", false
	}
	items, ok := ItemStarts(policy, bank)
	if !ok || len(items) != 1 {
		return "", false
	}
	digest, ok := memberText(policy, items[0], "pol")
	if !ok {
		return "", false
	}
	out := []byte(digest)
	for i, c := range out {
		if 'a' <= c && c <= 'z' {
			out[i] = c - 'a' + 'A'
		}
	}
	return string(out), true
}

// PcrSignature returns policy, the JSON that ukify writes for a PCR policy, with the sig of the first
// item of its sha256 member replaced by signature, a base64 signature over the policy digest. It fails when policy has no
// sha256 member.
func PcrSignature(policy string, signature string) (string, bool) {
	start, ok := DocumentStart(policy)
	if !ok || !isPrintable(signature) {
		return "", false
	}
	entries, ok := ReadEntries(policy, start)
	if !ok {
		return "", false
	}
	out := []byte("{")
	separator := ""
	signed := false
	for _, entry := range entries {
		out = append(AppendQuoted(append(out, separator...), entry.Key), ':')
		separator = ","
		if entry.Key != "sha256" {
			out, ok = appendCompact(out, policy, entry.Start)
			if !ok {
				return "", false
			}
			continue
		}
		items, ok := ItemStarts(policy, entry.Start)
		if !ok || len(items) == 0 {
			return "", false
		}
		// The first item keeps its members but sig, and its sig is signature.
		item, ok := ReadEntries(policy, items[0])
		if !ok {
			return "", false
		}
		out = append(out, '[', '{')
		for _, member := range item {
			if member.Key != "sig" {
				out = append(AppendQuoted(out, member.Key), ':')
				out, ok = appendCompact(out, policy, member.Start)
				if !ok {
					return "", false
				}
				out = append(out, ',')
			}
		}
		out = append(out, "\"sig\":"+quote(signature)+"}"...)
		for _, rest := range items[1:] {
			out, ok = appendCompact(append(out, ','), policy, rest)
			if !ok {
				return "", false
			}
		}
		out = append(out, ']')
		signed = true
	}
	return string(append(out, "}\n"...)), signed
}

// AttestationBundles returns the bundle of each attestation in answer, GitHub's JSON answer for an
// artifact's attestations, as compact JSON on a line of its own.
func AttestationBundles(answer string) (string, bool) {
	start, ok := DocumentStart(answer)
	if !ok {
		return "", false
	}
	list, ok := memberValue(answer, start, "attestations")
	if !ok {
		return "", false
	}
	items, ok := ItemStarts(answer, list)
	if !ok {
		return "", false
	}
	var out []byte
	for _, item := range items {
		bundle, ok := memberValue(answer, item, "bundle")
		if !ok {
			return "", false
		}
		out, ok = appendCompact(out, answer, bundle)
		if !ok {
			return "", false
		}
		out = append(out, '\n')
	}
	return string(out), true
}
