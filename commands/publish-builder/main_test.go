package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"commands/execute"
)

// fakeMachine replaces execute.Run. It records each command line, fails the lines that hold fails, writes the digest
// file of podman push, and answers a line from the first key of answers that it holds.
type fakeMachine struct {
	lines   []string
	answers map[string]string
	fails   string
}

const pushed = "sha256:0eb3e36bfb24dcd9bb1d1bece1531216b59539a8fde17ee80224af0653c92aa3"

// The test works in a copy of the files that publish-builder reads, where it may make go-version.
func installFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	root := t.TempDir()
	for file, content := range map[string]string{
		"settings.json": `{"REGION": "us-east-2", "BUILD_PARAMETER_PATH": "/sealed-go-linux-build/", "BUILDER_KEY": "alias/builder", "BUILDER_DIGEST_PARAMETER": "builder-digest"}`,
		"Containerfile": "FROM scratch\n", "signing-keys/key.asc": "key", "ca-bundle/main.go": "package main\n",
		"containers/sigstore-attachments.yaml": "default-docker:\n",
	} {
		path := filepath.Join(root, file)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(root+"/commands", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root + "/commands")
	m := &fakeMachine{answers: map[string]string{
		"get-public-key":        "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEI5diG2hrG65byoU554+9ZxHulj61PyYwX+tuFQFB++lw0tjlYa9ZIN6FBQujskf4eKYumzu0JtdgIZRWRjjfqQ==",
		"describe-repositories": "registry.example/sealed-go-linux-builder",
	}}
	saved := execute.Run
	t.Cleanup(func() { execute.Run = saved })
	execute.Run = func(command *exec.Cmd) error {
		line := strings.Join(command.Args, " ")
		m.lines = append(m.lines, line)
		if m.fails != "" && strings.Contains(line, m.fails) {
			return errors.New(line + " failed")
		}
		if i := slices.Index(command.Args, "--digestfile"); i >= 0 {
			return os.WriteFile(command.Args[i+1], []byte(pushed), 0o644)
		}
		for part, answer := range m.answers {
			if strings.Contains(line, part) {
				io.WriteString(command.Stdout, answer+"\n")
				return nil
			}
		}
		return nil
	}
	return m
}

func (m *fakeMachine) ran(part string) int {
	return slices.IndexFunc(m.lines, func(line string) bool { return strings.Contains(line, part) })
}

func TestPublishRecordsTheDigestOnlyOnceItsSignatureVerifies(t *testing.T) {
	m := installFakeMachine(t)
	if err := publish(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	previous := -1
	for _, step := range []string{"--target source-builder", "podman push", "cosign sign --yes --key awskms:///alias/builder", "--signature-policy", "put-parameter --name /sealed-go-linux-build/builder-digest --value " + pushed} {
		// The base image's pull also names a signature policy, so the step is searched after the previous one.
		position := slices.IndexFunc(m.lines[previous+1:], func(line string) bool { return strings.Contains(line, step) })
		if position < 0 {
			t.Fatalf("no command holds %q after line %d of %q", step, previous, m.lines)
		}
		previous += position + 1
	}

	refused := installFakeMachine(t)
	refused.fails = "podman pull -q --authfile"
	if err := publish(context.Background(), false); err == nil || refused.ran("put-parameter") >= 0 {
		t.Errorf("returned %v after %q", err, refused.lines)
	}
}

func TestPublishBuildsOnlyWhenTheInputsChange(t *testing.T) {
	m := installFakeMachine(t)
	if err := publish(context.Background(), true); err != nil || m.ran("podman") >= 0 {
		t.Errorf("update with no recorded builder returned %v after %q", err, m.lines)
	}

	for name, test := range map[string]struct {
		release string
		builds  bool
	}{"same release": {release: "gcc 16.2.0"}, "newer release": {release: "gcc 16.3.0", builds: true}} {
		t.Run(name, func(t *testing.T) {
			first := installFakeMachine(t)
			first.answers["build-toolchain versions"] = "gcc 16.2.0"
			if err := publish(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			_, tag, _ := strings.Cut(first.lines[first.ran("podman push")], "sealed-go-linux-builder:")
			second := installFakeMachine(t)
			second.answers["build-toolchain versions"] = test.release
			second.answers["get-parameters"], second.answers["describe-images"] = pushed, tag
			if err := publish(context.Background(), true); err != nil || (second.ran("--target source-builder") >= 0) != test.builds {
				t.Errorf("returned %v after %q", err, second.lines)
			}
		})
	}
}
