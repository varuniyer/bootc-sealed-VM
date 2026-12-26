// Package versionlist states the "<keyword> <name> <version>" lines of what built an image, which the release notes
// compare between releases, a section for each keyword.
package versionlist

import (
	"os/exec"
	"strings"
)

// BuilderKeyword and WebsiteKeyword start the lines of the image builder and of the website's tools.
const (
	BuilderKeyword = "builder"
	WebsiteKeyword = "website"
)

const (
	BuilderFile = "/usr/share/builder-versions"
	// WebsiteFile is the list of the website's tools, which build-site writes in the site's directory.
	WebsiteFile = "website-versions"
)

func Line(keyword, name, version string) string { return keyword + " " + name + " " + version + "\n" }

// ListPackageLines returns a "builder UBI-<stage>-<name> <version>-<release>" line for each package of the running
// system. The bootstrap and the website's stage take updates at different times, so stage keeps their names apart.
func ListPackageLines(stage string) (string, error) {
	installed, err := exec.Command("rpm", "-qa", "--qf", `%{NAME} %{VERSION}-%{RELEASE}\n`).Output()
	if err != nil {
		return "", err
	}
	var lines strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(string(installed)), "\n") {
		// rpm lists each imported signing key as a package.
		if !strings.HasPrefix(line, "gpg-pubkey ") {
			name, version, _ := strings.Cut(line, " ")
			lines.WriteString(Line(BuilderKeyword, "UBI-"+stage+"-"+name, version))
		}
	}
	return lines.String(), nil
}
