package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The variables of this file are what the tests replace. Each tool shares its program's standard
// error, which is written to the console.

// runTool runs the tool with input on its standard input and its standard output on the console.
var runTool = func(input string, name string, arguments ...string) error {
	command := exec.Command(name, arguments...)
	command.Stdin, command.Stdout, command.Stderr = strings.NewReader(input), os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// toolOutput returns what the tool writes to standard output.
var toolOutput = func(name string, arguments ...string) (string, error) {
	command := exec.Command(name, arguments...)
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return string(output), nil
}

var matchingPaths = filepath.Glob

// onlyMatch returns the one path that pattern matches.
func onlyMatch(pattern string) (string, error) {
	paths, err := matchingPaths(pattern)
	if err != nil {
		return "", err
	}
	if len(paths) != 1 {
		return "", fmt.Errorf("%d paths match %s, not one", len(paths), pattern)
	}
	return paths[0], nil
}
