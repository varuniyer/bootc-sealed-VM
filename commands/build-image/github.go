package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// inputsFile is each GitHub release's asset, which the next release compares with.
const inputsFile = "inputs.txt"

// These are the first fields of inputsFile's lines, and the names of the dependencies that its lines list.
const (
	dependencyLine = "dependency"
	repositoryLine = "repository"

	goName        = "Go"
	caddyName     = "Caddy"
	tailscaleName = "Tailscale"
	linuxName     = "Linux"
	llvmName      = "LLVM"
	refpolicyName = "refpolicy"
	selinuxName   = "SELinux"
)

// dependencies returns each version of each input of the inputs file other than a clone, under "<type>/<name>".
func dependencies(inputs string) map[string][]string {
	byDependency := map[string][]string{}
	for _, line := range strings.Split(inputs, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] == repositoryLine {
			continue
		}
		key := fields[0] + "/" + fields[1]
		if !slices.Contains(byDependency[key], fields[2]) {
			byDependency[key] = append(byDependency[key], fields[2])
			slices.Sort(byDependency[key])
		}
	}
	return byDependency
}

// dependencyChanges returns a line for each dependency whose version differs between the two inputs files.
func dependencyChanges(previousInputs, currentInputs string) []string {
	previous, current := dependencies(previousInputs), dependencies(currentInputs)
	var keys []string
	for key := range previous {
		keys = append(keys, key)
	}
	for key := range current {
		if _, known := previous[key]; !known {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	// releaseNotes returns a link to the version's release notes, for a dependency that publishes them.
	releaseNotes := func(dependency, newVersion string) string {
		switch dependency {
		case goName:
			return " (" + "[release notes](https://go.dev/doc/devel/release#" + newVersion + ")" + ")"
		case caddyName:
			return " (" + "[release notes](https://github.com/" + caddyRepository + "/releases/tag/" + newVersion + ")" + ")"
		case tailscaleName:
			return " (" + "[release notes](https://tailscale.com/changelog)" + ")"
		case linuxName:
			major, _, _ := strings.Cut(newVersion, ".")
			return " (" + "[changelog](https://cdn.kernel.org/pub/linux/kernel/v" + major + ".x/ChangeLog-" + newVersion + ")" + ")"
		case llvmName:
			return " (" + "[release notes](https://github.com/llvm/llvm-project/releases/tag/llvmorg-" + newVersion + ")" + ")"
		case refpolicyName:
			return " (" + "[release notes](https://github.com/SELinuxProject/refpolicy/releases)" + ")"
		case selinuxName:
			return " (" + "[release notes](https://github.com/SELinuxProject/selinux/releases/tag/v" + newVersion + ")" + ")"
		}
		return ""
	}
	var lines []string
	for _, key := range keys {
		_, dependency, _ := strings.Cut(key, "/")
		previousVersions, currentVersions := previous[key], current[key]
		for _, previousVersion := range previousVersions {
			if len(currentVersions) == 0 {
				lines = append(lines, "- The image no longer includes "+dependency+" "+previousVersion+".")
			}
			for _, newVersion := range currentVersions {
				if previousVersion != newVersion {
					lines = append(lines, "- "+dependency+" changed from "+previousVersion+" to "+newVersion+releaseNotes(dependency, newVersion)+".")
				}
			}
		}
		if len(previousVersions) == 0 {
			for _, newVersion := range currentVersions {
				lines = append(lines, "- The image now includes "+dependency+" "+newVersion+releaseNotes(dependency, newVersion)+".")
			}
		}
	}
	return lines
}

// publishGitHubRelease publishes the release of a published image to the GitHub repository, numbered after its latest
// one. inputsFile lists the image's dependencies, and clones are those of this repository's, the website's, and each
// project's CodeCommit repositories, the tagged one first.
func publishGitHubRelease(token, repository string, clones []string) error {
	previous, published, err := fetchLatestRelease(token, repository)
	if err != nil {
		return err
	}
	// A release's tag is v<number>.
	previousNumber := 0
	if published {
		if previousNumber, err = strconv.Atoi(strings.TrimPrefix(previous.tag, "v")); err != nil {
			return fmt.Errorf("the latest release's tag %s must be v<number>", previous.tag)
		}
	}
	tag := "v" + strconv.Itoa(previousNumber+1)

	inputs, err := os.ReadFile(inputsFile)
	if err != nil {
		return err
	}
	names, commits := make([]string, len(clones)), make([]string, len(clones))
	for i, clone := range clones {
		path, err := filepath.Abs(clone)
		if err == nil {
			path, err = filepath.EvalSymlinks(path)
		}
		if err != nil {
			return err
		}
		names[i] = filepath.Base(path)
		if commits[i], err = headCommit(clone); err != nil {
			return err
		}
		inputs = append(inputs, repositoryLine+" "+names[i]+" "+commits[i]+"\n"...)
	}
	notes := []string{"[Initial Release](https://github.com/" + repository + "/blob/" + tag + "/README.md)"}
	if published {
		notes = nil
		for i, clone := range clones {
			var previousCommit *string
			for _, line := range strings.Split(previous.inputs, "\n") {
				if fields := strings.Fields(line); len(fields) == 3 && fields[0] == repositoryLine && fields[1] == names[i] {
					previousCommit = &fields[2]
				}
			}
			known := previousCommit != nil
			if known {
				_, err := capture("git", "-C", clone, "rev-parse", "-q", "--verify", *previousCommit+"^{commit}")
				known = err == nil
			}
			if !known {
				notes = append(notes, "- "+names[i]+": the history since the previous release is unavailable, and the image builds commit "+commits[i]+".")
				continue
			}
			subjects, err := capture("git", "-C", clone, "log", "--no-merges", "--reverse", "--format="+names[i]+": %s (%h)", *previousCommit+".."+commits[i])
			if err != nil {
				return err
			}
			if subjects != "" {
				for _, subject := range strings.Split(subjects, "\n") {
					// The replacements keep a subject from adding markup or mentioning anyone, since GitHub renders them as
					// &, <, and @.
					notes = append(notes, "- "+strings.NewReplacer("&", "&amp;", "<", "&lt;", "@", "&#64;").Replace(subject))
				}
			}
		}
		notes = append(notes, dependencyChanges(previous.inputs, string(inputs))...)
	}
	text := ""
	for _, line := range notes {
		text += line + "\n"
	}
	// GitHub takes at most 125000 characters of notes, and longer notes keep the
	// whole lines of their first 120000 bytes, less the last.
	if len(text) > 125000 {
		text = text[:strings.LastIndexByte(strings.TrimSuffix(text[:120000], "\n"), '\n')+1] + "- These notes stop at GitHub's length limit, and " + inputsFile + " holds every version.\n"
	}
	return createRelease(token, repository, tag, commits[0], text, string(inputs))
}
