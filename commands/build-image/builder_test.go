package main

import (
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"commands/execute"
)

func TestPullBuilderTagsOnlyWhatPodmanVerified(t *testing.T) {
	// The test's copy of the file that Pull reads lies beside the other files that the build holds.
	attachments, err := os.ReadFile("../../containers/sigstore-attachments.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, public := testKey(t)
	block, _ := pem.Decode(public)
	for name, test := range map[string]struct {
		verified bool
	}{"verified": {true}, "refused": {false}} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			if err := errors.Join(os.Mkdir("containers", 0o755), os.WriteFile("containers/sigstore-attachments.yaml", attachments, 0o644)); err != nil {
				t.Fatal(err)
			}
			m.answers["get-parameter --name /sealed-go-linux-build/builder-digest"] = "sha256:0123"
			saved := execute.Run
			t.Cleanup(func() { execute.Run = saved })
			execute.Run = func(command *exec.Cmd) error {
				line := strings.Join(command.Args, " ")
				m.lines = append(m.lines, line)
				switch {
				case strings.Contains(line, "describe-repositories"):
					io.WriteString(command.Stdout, "registry.example/sealed-go-linux-builder\n")
				case strings.Contains(line, "get-public-key"):
					io.WriteString(command.Stdout, base64.StdEncoding.EncodeToString(block.Bytes)+"\n")
				case strings.HasPrefix(line, "podman pull") && !test.verified:
					return errors.New("a signature was required")
				}
				return nil
			}
			err := testBuild().pullBuilder()
			tagged := slices.Contains(m.lines, "podman tag registry.example/sealed-go-linux-builder@sha256:0123 localhost/source-builder")
			if (err == nil) != test.verified || tagged != test.verified {
				t.Errorf("returned %v after %q", err, m.lines)
			}
		})
	}
}
