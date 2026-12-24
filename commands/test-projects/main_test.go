package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"commands/execute"
)

func TestRunChecksReportsEachFailure(t *testing.T) {
	saved, savedDirectory := execute.Run, checksDirectory
	t.Cleanup(func() { execute.Run, checksDirectory = saved, savedDirectory })
	checksDirectory = t.TempDir()
	execute.Run = func(command *exec.Cmd) error {
		switch {
		case command.Args[0] == "go":
			// Argument 3 of the build is the clone's directory.
			if filepath.Base(command.Args[3]) == "solomail" {
				io.WriteString(command.Stderr, "no build\n")
				return errors.New("exit status 1")
			}
		case command.Args[0] == "cp":
		default:
			if project := filepath.Base(command.Dir); command.Args[0] != filepath.Join(checksDirectory, project+".check") {
				t.Errorf("%s ran %q", project, command.Args[0])
			}
			io.WriteString(command.Stdout, "checked\n")
			if filepath.Base(command.Dir) == "david" {
				return errors.New("exit status 1")
			}
		}
		return nil
	}
	err := runChecks(context.Background(), []string{"confined", "david", "solomail"})
	if err == nil || err.Error() != "The checks of david solomail failed." {
		t.Errorf("runChecks = %v", err)
	}
	for project, want := range map[string]string{"david": "checked\n", "solomail": "no build\n"} {
		if log, _ := os.ReadFile(filepath.Join(checksDirectory, project+".log")); string(log) != want {
			t.Errorf("%s.log holds %q", project, log)
		}
	}
}
