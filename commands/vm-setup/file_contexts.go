package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// contextsDirectory holds the loaded policy's files of SELinux contexts.
const contextsDirectory = "/etc/selinux/refpolicy/contexts/"

// fileContextsDirectory holds the loaded policy's labels of paths.
const fileContextsDirectory = contextsDirectory + "files/"

// fileContextSpec is one pattern's label. An exact pattern holds only literal characters and precedes every other, and
// fileType is the letter of its type flag, such as d, '-' for a regular file, or 0 for every type.
type fileContextSpec struct {
	literalPrefix string
	exact         bool
	pattern       *regexp.Regexp
	fileType      byte
	context       string
}

// fileContexts holds the labels of paths as libselinux's file_contexts files state them.
type fileContexts struct {
	specs         []fileContextSpec
	substitutions [][2]string
}

const patternMetacharacters = `.^$?*+|[({`

// literalPrefix returns the text that the pattern requires at the start of a path, with its escapes removed,
// and whether the whole pattern is that text.
func literalPrefix(pattern string) (string, bool) {
	var prefix strings.Builder
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\' && i+1 < len(pattern) && strings.IndexByte(patternMetacharacters+`)]}\-/`, pattern[i+1]) >= 0:
			i++
			prefix.WriteByte(pattern[i])
		case c == '\\':
			return prefix.String(), false
		case strings.IndexByte(patternMetacharacters, c) >= 0:
			text := prefix.String()
			// A repetition may drop the character before it, and an alternation may drop every character.
			if (c == '?' || c == '*' || c == '{') && text != "" {
				text = text[:len(text)-1]
			}
			if strings.Contains(pattern[i:], "|") {
				text = ""
			}
			return text, false
		default:
			prefix.WriteByte(c)
		}
	}
	return prefix.String(), true
}

// parseFileContexts reads the lines "pattern [-type] context" of each text, in the order that the files take
// precedence, and the lines "alias path" of each substitution text.
func parseFileContexts(texts []string, substitutionTexts []string) (*fileContexts, error) {
	parsed := &fileContexts{}
	lines := func(text string, each func([]string) error) error {
		for _, line := range strings.Split(text, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
				continue
			}
			if err := each(fields); err != nil {
				return fmt.Errorf("the line %q: %w", line, err)
			}
		}
		return nil
	}
	for _, text := range texts {
		if err := lines(text, func(fields []string) error {
			spec := fileContextSpec{context: fields[len(fields)-1]}
			switch {
			case len(fields) == 3 && len(fields[1]) == 2 && fields[1][0] == '-' && strings.IndexByte("-dcblsp", fields[1][1]) >= 0:
				spec.fileType = fields[1][1]
			case len(fields) != 2:
				return errors.New("want a pattern, an optional file type, and a context")
			}
			spec.literalPrefix, spec.exact = literalPrefix(fields[0])
			if !spec.exact {
				var err error
				if spec.pattern, err = regexp.Compile(`(?s)\A(?:` + fields[0] + `)\z`); err != nil {
					return err
				}
			}
			parsed.specs = append(parsed.specs, spec)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	for _, text := range substitutionTexts {
		if err := lines(text, func(fields []string) error {
			if len(fields) != 2 {
				return errors.New("want an alias and a path")
			}
			// An alias with a "*" component names systemd's extension directories, which the VM lacks.
			if !strings.Contains(fields[0], "*") {
				parsed.substitutions = append(parsed.substitutions, [2]string{fields[0], fields[1]})
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

// loadedFileContexts reads the loaded policy's file_contexts, and the files beside it that the policy has, as
// libselinux does.
func loadedFileContexts() (*fileContexts, error) {
	presentTexts := func(names ...string) []string {
		var read []string
		for _, name := range names {
			if text, ok := readFile(fileContextsDirectory + name); ok {
				read = append(read, text)
			}
		}
		return read
	}
	entries, ok := readFile(fileContextsDirectory + "file_contexts")
	if !ok {
		return nil, errors.New("the policy's file_contexts could not be read")
	}
	return parseFileContexts(append([]string{entries}, presentTexts("file_contexts.homedirs", "file_contexts.local")...),
		presentTexts("file_contexts.subs", "file_contexts.subs_dist"))
}

// lookup returns the context of the path of the file type. It returns true only for a match whose context
// differs from "<<none>>".
func (c *fileContexts) lookup(path string, fileType byte) (string, bool) {
	for _, substitution := range c.substitutions {
		if rest, found := strings.CutPrefix(path, substitution[0]); found && (rest == "" || rest[0] == '/') {
			path = strings.TrimSuffix(substitution[1], "/") + rest
			break
		}
	}
	best := -1
	// The last exact pattern wins, and otherwise the last other pattern.
	for i := len(c.specs) - 1; i >= 0; i-- {
		spec := &c.specs[i]
		if spec.fileType != 0 && spec.fileType != fileType || !strings.HasPrefix(path, spec.literalPrefix) {
			continue
		}
		if spec.exact {
			if path == spec.literalPrefix {
				best = i
				break
			}
		} else if best < 0 && spec.pattern.MatchString(path) {
			best = i
		}
	}
	if best < 0 || c.specs[best].context == "<<none>>" {
		return "", false
	}
	return c.specs[best].context, true
}
