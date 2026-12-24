package commands

import (
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// integerText matches at most 18 digits, so strconv.Atoi returns the exact value of each match.
var integerText = regexp.MustCompile(`\A[0-9]{1,18}\z`)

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

// SettingAssignments returns a bash assignment of each member of document, the JSON object of
// settings.json, on a line of its own, like REPOSITORY='bootc-sealed-VM'.
func SettingAssignments(document string) (string, bool) {
	members, ok := Settings(document)
	if !ok {
		return "", false
	}
	var out strings.Builder
	for _, name := range slices.Sorted(maps.Keys(members)) {
		out.WriteString(name + "='" + strings.ReplaceAll(members[name], "'", `'\''`) + "'\n")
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

// underscored returns the name with underscores in place of hyphens, which modprobe treats as one
// character in a module's name.
func underscored(name string) string {
	return strings.ReplaceAll(name, "-", "_")
}

// moduleName returns the name that modprobe gives the module file at path.
func moduleName(path string) string {
	name := path[strings.LastIndex(path, "/")+1:]
	if end := strings.Index(name, ".ko"); end >= 0 {
		name = name[:end]
	}
	return underscored(name)
}

type listedModule struct{ file, name string }

// listedModules returns the modules that the .conf files of directory list, one a line, apart from
// the lines that are blank or comments, which begin with "#" or ";".
func listedModules(directory string) ([]listedModule, bool) {
	files, ok := listDirectory(directory)
	if !ok {
		logLine("The files of " + directory + " could not be listed.")
		return nil, false
	}
	var modules []listedModule
	for _, file := range files {
		if !strings.HasSuffix(file, ".conf") {
			continue
		}
		text, ok := readFile(directory + "/" + file)
		if !ok {
			logLine("The module list " + directory + "/" + file + " could not be read.")
			return nil, false
		}
		for _, line := range strings.Split(text, "\n") {
			fields := strings.Fields(line)
			if len(fields) != 0 && fields[0][0] != '#' && fields[0][0] != ';' {
				modules = append(modules, listedModule{directory + "/" + file, fields[0]})
			}
		}
	}
	return modules, true
}

// ModuleBlocklist returns an install line for each loadable module of the kernel in kernelDirectory
// except the modules that loadDirectory's .conf files name and the modules those need. It fails when
// a file names a module that the kernel lacks.
func ModuleBlocklist(kernelDirectory string, loadDirectory string) (string, bool) {
	dependencyList, ok := readFile(kernelDirectory + "/modules.dep")
	if !ok {
		return "", false
	}
	builtinList, ok := readFile(kernelDirectory + "/modules.builtin")
	if !ok {
		return "", false
	}
	// modules.dep lists each module's dependencies in full, the dependencies of dependencies included.
	dependencies := map[string][]string{}
	for _, line := range strings.Split(dependencyList, "\n") {
		module, needs, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		name := moduleName(module)
		dependencies[name] = nil
		for _, need := range strings.Fields(needs) {
			dependencies[name] = append(dependencies[name], moduleName(need))
		}
	}
	builtin := map[string]bool{}
	for _, line := range strings.Split(builtinList, "\n") {
		builtin[moduleName(line)] = true
	}
	modules, ok := listedModules(loadDirectory)
	if !ok {
		return "", false
	}
	needed := map[string]bool{}
	for _, module := range modules {
		name := underscored(module.name)
		if _, loadable := dependencies[name]; !loadable && !builtin[name] {
			logLine(module.file + " names " + quote(module.name) + ", which the kernel has no module or built-in code for.")
			return "", false
		}
		needed[name] = true
		for _, need := range dependencies[name] {
			needed[need] = true
		}
	}
	var refused []string
	for name := range dependencies {
		if !needed[name] {
			refused = append(refused, "install "+name+" /bin/false\n")
		}
	}
	sort.Strings(refused)
	return strings.Join(refused, ""), true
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
