package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"commands"
)

// The variables of this file are the program's contact with the outside apart from the files under its working
// directory, fetch's downloads, and the requests of sendGitHub, and the tests replace them.

var run = func(commandLine ...string) error {
	command := exec.Command(commandLine[0], commandLine[1:]...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(commandLine, " "), err)
	}
	return nil
}

// capture returns what the command line writes to standard output, without the newlines at its end.
var capture = func(commandLine ...string) (string, error) {
	command := exec.Command(commandLine[0], commandLine[1:]...)
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", strings.Join(commandLine, " "), err)
	}
	return strings.TrimRight(string(output), "\n"), nil
}

var pause = time.Sleep

var instanceMetadata = commands.InstanceMetadata
