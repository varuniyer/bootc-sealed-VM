// Command build-toolchain builds a compiler, a C library, and build tools from upstream's signed sources. "cross" runs
// on a bootstrap, whose compiler builds a cross compiler that builds a sysroot.
package main

import (
	"cmp"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"commands/execute"
)

func main() {
	err := errors.New("usage: build-toolchain cross <signing keys> <sources> <sysroot> <work>")
	if len(os.Args) == 6 && os.Args[1] == "cross" {
		keys, sourcesDirectory, sysroot, work := os.Args[2], os.Args[3], os.Args[4], os.Args[5]
		err = errors.Join(os.MkdirAll(sourcesDirectory, 0o755), os.MkdirAll(sysroot, 0o755), os.MkdirAll(work, 0o755))
		if err == nil {
			err = fetchSources(keys, sourcesDirectory)
		}
		var build string
		if err == nil {
			build, err = execute.Output(exec.Command("gcc", "-dumpmachine"))
		}
		if err == nil {
			// The builder runs one compiler for each CPU, or as many as the jobs variable states.
			err = (&builder{sourcesDirectory: sourcesDirectory, sysroot: sysroot, work: work, build: strings.TrimSpace(build),
				jobs: cmp.Or(os.Getenv("jobs"), strconv.Itoa(runtime.NumCPU()))}).cross()
		}
	}
	if err != nil {
		os.Stderr.WriteString("build-toolchain: " + err.Error() + "\n")
		os.Exit(1)
	}
}
