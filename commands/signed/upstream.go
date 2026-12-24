package signed

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"commands/execute"
	"commands/fetch"
)

// Tar downloads the xz tarball at url and its signature, which covers the uncompressed tar, to directory, and
// returns the tar's path once one of the keys has verified it.
func Tar(keys, url, directory string) (string, error) {
	name := filepath.Join(directory, filepath.Base(url))
	tar := strings.TrimSuffix(name, ".xz")
	signatureURL := strings.TrimSuffix(url, ".xz") + ".sign"
	if err := fetch.ToDirectory(directory, url, signatureURL); err != nil {
		return "", err
	}
	if err := execute.Run(exec.Command("xz", "-d", name)); err != nil {
		return "", err
	}
	if err := Detached(keys, filepath.Join(directory, filepath.Base(signatureURL)), tar); err != nil {
		os.Remove(tar)
		return "", err
	}
	return tar, nil
}
