package codecommit

import (
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"commands/execute"
)

func TestCloneKeepsTheCredentialOutOfTheCommandLines(t *testing.T) {
	saved := execute.Run
	t.Cleanup(func() { execute.Run = saved })
	var commands []*exec.Cmd
	execute.Run = func(command *exec.Cmd) error {
		commands = append(commands, command)
		if command.Args[0] == "aws" {
			io.WriteString(command.Stdout, "username=u\npassword=p\n")
		}
		return nil
	}
	if err := Clone("r", []string{"website=site"}); err != nil {
		t.Fatal(err)
	}
	clone := commands[len(commands)-1]
	if !slices.Contains(clone.Env, "GIT_CONFIG_VALUE_0=Authorization: Basic dTpw") || strings.Contains(strings.Join(clone.Args, " "), "dTpw") {
		t.Errorf("ran %q with the environment %q", clone.Args, clone.Env)
	}
}
