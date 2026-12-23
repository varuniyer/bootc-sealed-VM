package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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

var readFile = os.ReadFile

// deviceNumbers returns the major and minor numbers of the device file at path.
var deviceNumbers = func(path string) (uint64, uint64, error) {
	var status syscall.Stat_t
	if err := syscall.Stat(path, &status); err != nil {
		return 0, 0, fmt.Errorf("%s: %w", path, err)
	}
	if status.Mode&syscall.S_IFMT != syscall.S_IFBLK {
		return 0, 0, fmt.Errorf("%s is not a block device", path)
	}
	device := uint64(status.Rdev)
	return device>>8&0xfff | device>>32&^0xfff, device&0xff | device>>12&^0xff, nil
}

var resolveLink = filepath.EvalSymlinks

// replaceProcess executes the tool in place of this program, so the tool's status is the step's.
var replaceProcess = func(name string, arguments ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{name}, arguments...), os.Environ())
}
