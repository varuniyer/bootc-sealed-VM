package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// fakeMachine stands in for the functions of machine.go, and records each tool run.
type fakeMachine struct {
	outputs map[string]string
	runs    []string
}

func installFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	m := &fakeMachine{outputs: map[string]string{}}
	savedRun, savedOutput, savedGlob := runTool, toolOutput, matchingPaths
	t.Cleanup(func() {
		runTool, toolOutput, matchingPaths = savedRun, savedOutput, savedGlob
	})
	tool := func(name string, arguments []string) error {
		line := name + " " + strings.Join(arguments, " ")
		m.runs = append(m.runs, line)
		return nil
	}
	runTool = func(_ string, name string, arguments ...string) error {
		return tool(name, arguments)
	}
	toolOutput = func(name string, arguments ...string) (string, error) {
		err := tool(name, arguments)
		return m.outputs[name], err
	}
	return m
}

func tools(runs []string) []string {
	var names []string
	for _, run := range runs {
		name, _, _ := strings.Cut(run, " ")
		names = append(names, name)
	}
	return names
}

func TestSetUpImageStops(t *testing.T) {
	for name, test := range map[string]struct {
		label    string
		accounts string
		last     string
	}{
		"the init without its label":       {"system_u:object_r:bin_t:s0\n", "root:*:1:0:99999:7:::\n", "matchpathcon"},
		"a root entry without a password":  {"system_u:object_r:init_exec_t:s0\n", "root::0:0::/root:/bin/sh\n", "lsinitrd"},
		"a root entry that names a shadow": {"system_u:object_r:init_exec_t:s0\n", "root:x:0:0::/root:/bin/sh\n", "lsinitrd"},
		"no root entry":                    {"system_u:object_r:init_exec_t:s0\n", "nobody:*:65534:65534::/:\n", "lsinitrd"},
	} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			matchingPaths = func(pattern string) ([]string, error) { return []string{strings.Replace(pattern, "*", "one", 1)}, nil }
			m.outputs["matchpathcon"], m.outputs["lsinitrd"] = test.label, test.accounts
			err := setUpImage()
			if names := tools(m.runs); err == nil || names[len(names)-1] != test.last {
				t.Errorf("returned %v and ran %q", err, m.runs)
			}
		})
	}
}

func TestImagePassesOverATree(t *testing.T) {
	root := t.TempDir()
	file, directory, link := filepath.Join(root, "file"), filepath.Join(root, "directory"), filepath.Join(root, "link")
	if err := errors.Join(os.WriteFile(file, nil, 0o600), os.Mkdir(directory, 0o700), os.Symlink("file", link),
		syscall.Chmod(file, 0o6775), syscall.Chmod(directory, 0o3777)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(removeGroupAndOtherWrite([]string{root}), removePrivileges([]string{root})); err != nil {
		t.Fatal(err)
	}
	// A directory keeps its set-gid and sticky bits.
	for path, want := range map[string]uint32{file: 0o755, directory: 0o3755} {
		var status syscall.Stat_t
		if err := syscall.Stat(path, &status); err != nil || status.Mode&0o7777 != want {
			t.Errorf("%s has mode %o, want %o (%v)", path, status.Mode&0o7777, want, err)
		}
	}
}
