// Package formatting checks the Go sources of a module against gofmt, for each module's tests.
package formatting

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Unformatted returns the Go files under directory that gofmt would change.
func Unformatted(directory string) ([]string, error) {
	var unformatted []string
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		formatted, err := format.Source(source)
		if err == nil && !bytes.Equal(source, formatted) {
			unformatted = append(unformatted, path)
		}
		return err
	})
	return unformatted, err
}
