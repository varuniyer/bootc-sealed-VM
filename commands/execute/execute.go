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
