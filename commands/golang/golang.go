// Package golang installs upstream's Go.
package golang

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"commands/execute"
	"commands/fetch"
	"commands/signed"
)

// FetchNewest returns the newest Go release that go.dev names, such as go1.27.5.
func FetchNewest() (string, error) {
	answer, err := fetch.Text("https://go.dev/VERSION?m=text")
	version, _, _ := strings.Cut(answer, "\n")
	if err == nil && version == "" {
		err = errors.New("go.dev answered with an empty Go release")
	}
	return version, err
}

// Install unpacks upstream's arm64 Go of the version into /go, and accepts its archive only under Google's
// signature, whose key signingKey holds.
func Install(version, signingKey string) error {
	if strings.Contains(version, "/") {
		return errors.New(version + " must name a Go release")
	}
	directory, err := os.MkdirTemp("", "go")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	archive := filepath.Join(directory, version+".linux-arm64.tar.gz")
	url := "https://go.dev/dl/" + filepath.Base(archive)
	if err := fetch.ToDirectory(directory, url, url+".asc"); err != nil {
		return err
	}
	if err := signed.Detached(signingKey, archive+".asc", archive); err != nil {
		return err
	}
	return execute.Run(exec.Command("tar", "-xzf", archive, "-C", "/"))
}
