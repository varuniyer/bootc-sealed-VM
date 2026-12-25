// Package execute runs programs for the commands of the build. The VM boot's runCommand is apart from it:
// its error goes to the boot log, and only where the program failed to start.
package execute

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// GoDirectory holds the programs of the Go release that go-version names.
const GoDirectory = "/go/bin"

// GoEnvironment is the environment in which that release builds static programs with its own toolchain, with the
// variables added.
func GoEnvironment(variables ...string) []string {
	return append(append(os.Environ(), "PATH="+GoDirectory+":"+os.Getenv("PATH"), "GOTOOLCHAIN=local", "CGO_ENABLED=0"), variables...)
}

// Run is a variable so that tests can record a command in place of running it.
var Run = func(command *exec.Cmd) error {
	if command.Stdout == nil {
		command.Stdout = os.Stdout
	}
	if command.Stderr == nil {
		command.Stderr = os.Stderr
	}
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(command.Args, " "), err)
	}
	return nil
}

// The standard error of Output's command still reaches the console, through Run.
func Output(command *exec.Cmd) (string, error) {
	var stdout bytes.Buffer
	command.Stdout = &stdout
	err := Run(command)
	return stdout.String(), err
}

func TrimmedOutput(command *exec.Cmd) (string, error) {
	output, err := Output(command)
	return strings.TrimSpace(output), err
}
