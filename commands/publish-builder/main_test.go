package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"commands/execute"
)

// fakeMachine replaces execute.Run. It records each command line, fails the lines that hold fails, exits
// signed-go-build fetch with the status fetch, and writes the image that mkfs.erofs would.
type fakeMachine struct {
	lines []string
	fails string
	fetch string
}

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
	m := &fakeMachine{fetch: "3"}
	saved := execute.Run
	t.Cleanup(func() { execute.Run = saved })
	execute.Run = func(command *exec.Cmd) error {
		line := strings.Join(command.Args, " ")
		m.lines = append(m.lines, line)
		if m.fails != "" && strings.Contains(line, m.fails) {
			return errors.New(line + " failed")
		}
		switch {
		case strings.Contains(line, "signed-go-build fetch"):
			return exec.Command("sh", "-c", "exit "+m.fetch).Run()
		case strings.Contains(line, "mkfs.erofs"):
			directory, _, _ := strings.Cut(command.Args[slices.Index(command.Args, "-v")+1], ":")
			return os.WriteFile(filepath.Join(directory, "builder.erofs"), []byte("image"), 0o644)
		}
		return nil
	}
	return m
}

func (m *fakeMachine) ran(part string) int {
	return slices.IndexFunc(m.lines, func(line string) bool { return strings.Contains(line, part) })
}

func TestPublishRecordsTheDigestOnlyOnceTheImageIsPublished(t *testing.T) {
	m := installFakeMachine(t)
	if err := publish(context.Background()); err != nil {
		t.Fatal(err)
	}
	published, recorded := m.ran("signed-go-build publish"), m.ran("put-parameter --name /sealed-go-linux-build/builder-digest --value sha256:")
	if built := m.ran("--target source-builder"); built < 0 || published < built || recorded < published {
		t.Errorf("ran %q", m.lines)
	}

	refused := installFakeMachine(t)
	refused.fails = "signed-go-build publish"
	if err := publish(context.Background()); err == nil || refused.ran("put-parameter") >= 0 {
		t.Errorf("returned %v after %q", err, refused.lines)
	}
}

func TestPublishBuildsOnlyAnOutOfDateBuilder(t *testing.T) {
	for name, test := range map[string]struct {
		fetch string
		fails bool
	}{"up to date": {fetch: "0"}, "failed fetch": {fetch: "1", fails: true}} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			m.fetch = test.fetch
			if err := publish(context.Background()); (err != nil) != test.fails || m.ran("--target source-builder") >= 0 {
				t.Errorf("returned %v after %q", err, m.lines)
			}
		})
	}
}
