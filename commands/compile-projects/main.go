// Command compile-projects compiles each project of /project-sources into /build/<project>, in the projects-compile
// stage. A server's module stands at its project's root, and an init's in the project's init/. A root module of library
// packages alone, such as one that holds the project's check, compiles to nothing.
package main

import (
	"errors"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"

	"commands/execute"
)

var (
	sourcesDirectory = "/project-sources"
	buildDirectory   = "/build"
)

// goBuild compiles with the go-release stage's Go. The servers and the init import only Go's standard library, so the
// compile runs with module downloads off.
func goBuild(directory string, arguments ...string) error {
	command := exec.Command("/go/bin/go", append([]string{"build"}, arguments...)...)
	command.Dir = directory
	command.Env = append(os.Environ(), "PATH=/go/bin:"+os.Getenv("PATH"), "GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOPROXY=off", "GOFLAGS=-trimpath -buildvcs=false")
	return execute.Run(command)
}

func compile() error {
	initModules, err := filepath.Glob(sourcesDirectory + "/*/init/go.mod")
	if err != nil {
		return err
	}
	for _, moduleFile := range initModules {
		directory := filepath.Dir(moduleFile)
		programDirectory := filepath.Join(buildDirectory, filepath.Base(filepath.Dir(directory)))
		if err := os.MkdirAll(programDirectory, 0o755); err != nil {
			return err
		}
		if err := goBuild(directory, "-o", programDirectory+"/", "./..."); err != nil {
			return err
		}
	}
	rootModules, err := filepath.Glob(sourcesDirectory + "/*/go.mod")
	if err != nil {
		return err
	}
	// A root module is a server's where the directory's own Go files, built without cgo, make a main package.
	withoutCgo := build.Default
	withoutCgo.CgoEnabled = false
	for _, moduleFile := range rootModules {
		directory := filepath.Dir(moduleFile)
		found, err := withoutCgo.ImportDir(directory, 0)
		var noGoFiles *build.NoGoError
		if errors.As(err, &noGoFiles) {
			continue
		}
		if err != nil {
			return err
		}
		if !found.IsCommand() {
			continue
		}
		if err := goBuild(directory, "-o", filepath.Join(buildDirectory, filepath.Base(directory)), "."); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if err := compile(); err != nil {
		os.Stderr.WriteString("compile-projects: " + err.Error() + "\n")
		os.Exit(1)
	}
}
