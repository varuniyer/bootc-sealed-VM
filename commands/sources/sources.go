// Package sources names the sources of a test verdict.
package sources

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Hash returns a digest of the Go release and the commits of the clones, in order. The test instance's verdict names
// it, so a build takes only a verdict on the sources that it builds.
func Hash(goVersion string, commits []string) string {
	sum := sha256.Sum256([]byte(goVersion + "\n" + strings.Join(commits, "\n") + "\n"))
	return hex.EncodeToString(sum[:])
}
