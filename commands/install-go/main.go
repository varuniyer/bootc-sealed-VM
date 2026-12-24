// Command install-go unpacks into /go the Go release that the file of its first argument names, under the signing
// key of its second. A missing or empty file gets go.dev's newest release, which the file then names to later
// steps.
package main

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"commands/golang"
)

var newest, installGo = golang.FetchNewest, golang.Install

func install(arguments []string) error {
	if len(arguments) != 2 {
		return errors.New("usage: install-go <version file> <signing key>")
	}
	content, err := os.ReadFile(arguments[0])
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(content) == 0 {
		var version string
		if version, err = newest(); err == nil {
			content = []byte(version + "\n")
			err = os.WriteFile(arguments[0], content, 0o644)
		}
	}
	if err != nil {
		return err
	}
	version := strings.TrimSpace(string(content))
	if version == "" {
		return errors.New(arguments[0] + " must name a Go release")
	}
	return installGo(version, arguments[1])
}

func main() {
	if err := install(os.Args[1:]); err != nil {
		os.Stderr.WriteString("install-go: " + err.Error() + "\n")
		os.Exit(1)
	}
}
