// Command build-toolchain fetches the sources of a compiler, a C library, and build tools, and accepts each only
// under its upstream's signature.
package main

import (
	"errors"
	"os"
)

func main() {
	err := errors.New("usage: build-toolchain cross <signing keys> <sources>")
	if len(os.Args) == 4 && os.Args[1] == "cross" {
		if err = os.MkdirAll(os.Args[3], 0o755); err == nil {
			err = fetchSources(os.Args[2], os.Args[3])
		}
	}
	if err != nil {
		os.Stderr.WriteString("build-toolchain: " + err.Error() + "\n")
		os.Exit(1)
	}
}
