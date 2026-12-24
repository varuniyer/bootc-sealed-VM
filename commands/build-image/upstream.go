package main

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"commands"
	"commands/fetch"
)

// versions are the releases of the sources whose newest release each build takes.
type versions struct{ kernel, llvm, refpolicy, selinux string }

// newestLLVM returns the largest version of the listing's archives.
func newestLLVM(listing string) (string, bool) {
	// The pattern matches only the final releases, of the form llvm-X.Y.Z, in the listing.
	matches := regexp.MustCompile(`href="llvm-([0-9]+)\.([0-9]+)\.([0-9]+)-aarch64\.tar\.xz"`).FindAllStringSubmatch(listing, -1)
	if len(matches) == 0 {
		return "", false
	}
	largest := slices.MaxFunc(matches, func(a, b []string) int {
		for i := 1; i <= 3; i++ {
			x, _ := strconv.Atoi(a[i])
			y, _ := strconv.Atoi(b[i])
			if c := cmp.Compare(x, y); c != 0 {
				return c
			}
		}
		return 0
	})
	return largest[1] + "." + largest[2] + "." + largest[3], true
}

// releaseVersion returns the version of the tag of GitHub's answer about a latest release, such as 3.12.1 of
// v3.12.1 and 2.20260922 of RELEASE_2_20260922.
func releaseVersion(answer string) (string, bool) {
	tag, ok := commands.MemberText(answer, "tag_name")
	tag = strings.TrimSpace(tag)
	if rest, found := strings.CutPrefix(tag, "RELEASE_"); found {
		tag = strings.Replace(rest, "_", ".", 1)
	} else {
		tag = strings.TrimPrefix(tag, "v")
	}
	return tag, ok
}

// upstreamVersions asks each project for its newest release. The stages that fetch each release check its
// signature, so these answers only choose among signed releases.
func upstreamVersions() (versions, error) {
	var newest versions
	for _, source := range []struct {
		url     string
		version *string
		read    func(string) (string, bool)
	}{
		{"https://www.kernel.org/releases.json", &newest.kernel, commands.NewestKernel},
		{"https://mirrors.edge.kernel.org/pub/tools/llvm/files/", &newest.llvm, newestLLVM},
		{"https://api.github.com/repos/SELinuxProject/refpolicy/releases/latest", &newest.refpolicy, releaseVersion},
		{"https://api.github.com/repos/SELinuxProject/selinux/releases/latest", &newest.selinux, releaseVersion},
	} {
		answer, err := fetch.Text(source.url)
		if err != nil {
			return versions{}, err
		}
		version, ok := source.read(answer)
		// A version reaches a URL and a build argument, so each holds digits and dots alone.
		if !ok || !regexp.MustCompile(`\A[0-9]+(\.[0-9]+)+\z`).MatchString(version) {
			return versions{}, errors.New(source.url + " names no release")
		}
		*source.version = version
	}
	return newest, nil
}
