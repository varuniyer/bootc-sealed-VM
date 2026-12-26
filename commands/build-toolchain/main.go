// Command build-toolchain builds a compiler, a C library, and build tools from upstream's signed sources. "cross"
// runs on a bootstrap, whose compiler builds a cross compiler that builds a sysroot. "native" then runs inside that
// sysroot and builds the rest with the sysroot's own compiler.
package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"commands/execute"
	"commands/versionlist"
)

// newBuilder returns a builder that runs one compiler for each CPU, or as many as the jobs variable states.
func newBuilder(sourcesDirectory, sysroot, work string) (*builder, error) {
	build, err := execute.Output(exec.Command("gcc", "-dumpmachine"))
	if err != nil {
		return nil, err
	}
	return &builder{sourcesDirectory: sourcesDirectory, sysroot: sysroot, work: work, build: strings.TrimSpace(build),
		jobs: cmp.Or(os.Getenv("jobs"), strconv.Itoa(runtime.NumCPU()))}, nil
}

func main() {
	err := errors.New("usage: build-toolchain cross <signing keys> <sources> <sysroot> <work> | native <sources> <work> | versions")
	switch arguments := os.Args[1:]; {
	case len(arguments) == 1 && arguments[0] == "versions":
		err = nil
		for _, s := range sources {
			var fetched newestRelease
			if fetched, err = s.fetchNewestRelease(); err != nil {
				break
			}
			fmt.Println(s.name, fetched.version, fetched.address)
		}
	case len(arguments) == 3 && arguments[0] == "native":
		var b *builder
		if err = os.MkdirAll(arguments[2], 0o755); err == nil {
			b, err = newBuilder(arguments[1], "", arguments[2])
		}
		if err == nil {
			err = b.native()
		}
	case len(arguments) == 5 && arguments[0] == "cross":
		keys, sourcesDirectory, sysroot, work := arguments[1], arguments[2], arguments[3], arguments[4]
		err = errors.Join(os.MkdirAll(sourcesDirectory, 0o755), os.MkdirAll(sysroot, 0o755), os.MkdirAll(work, 0o755))
		if err == nil {
			err = fetchSources(keys, sourcesDirectory)
		}
		var b *builder
		if err == nil {
			b, err = newBuilder(sourcesDirectory, sysroot, work)
		}
		if err == nil {
			err = b.cross()
		}
		var versions string
		if err == nil {
			versions, err = versionlist.ListPackageLines("bootstrap")
		}
		for _, s := range sources {
			var line []byte
			if err == nil {
				line, err = os.ReadFile(filepath.Join(sourcesDirectory, s.name) + versionSuffix)
			}
			versions += string(line)
		}
		file := filepath.Join(sysroot, versionlist.BuilderFile)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(file), 0o755)
		}
		if err == nil {
			err = os.WriteFile(file, []byte(versions), 0o644)
		}
	}
	if err != nil {
		os.Stderr.WriteString("build-toolchain: " + err.Error() + "\n")
		os.Exit(1)
	}
}
