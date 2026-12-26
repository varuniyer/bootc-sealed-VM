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

// installFakeMachine works in a copy of the files that publish-builder reads and records each command line. fetch is
// the exit status of signed-go-build fetch.
func installFakeMachine(t *testing.T, fetch string) *[]string {
	t.Helper()
	root := t.TempDir()
	for file, content := range map[string]string{
		"settings.json": `{"BUILD_PARAMETER_PATH": "/sealed-go-linux-build/", "BUILDER_KEY": "alias/builder", "BUILDER_DIGEST_PARAMETER": "builder-digest"}`,
		"go-version":    "go1.27.5\n", "build-stage/main.go": "package main\n", "signing-keys/key.asc": "key", "ca-bundle/main.go": "package main\n",
		"builder-output/.keep": "", "ubi-packages/rpmdb.sqlite": "packages",
	} {
		path := filepath.Join(root, file)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.RemoveAll(root+"/builder-output"), os.Mkdir(root+"/commands", 0o755)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root + "/commands")
	lines := &[]string{}
	savedRun, savedClone := execute.Run, clone
	t.Cleanup(func() { execute.Run, clone = savedRun, savedClone })
	clone = func(string, []string) error { return nil }
	execute.Run = func(command *exec.Cmd) error {
		line := strings.Join(command.Args, " ")
		*lines = append(*lines, line)
		switch {
		case strings.Contains(line, "signed-go-build fetch"):
			return exec.Command("sh", "-c", "exit "+fetch).Run()
		case strings.Contains(line, "mkfs.erofs"):
			return os.WriteFile("builder-output/builder.erofs", []byte("image"), 0o644)
		case strings.Contains(line, "rev-parse"):
			io.WriteString(command.Stdout, "c0ffee\n")
		}
		return nil
	}
	return lines
}

func ran(lines []string, part string) int {
	return slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, part) })
}

func TestPublishBuildsOnlyAnOutOfDateBuilder(t *testing.T) {
	for name, test := range map[string]struct {
		fetch         string
		builds, fails bool
	}{"up to date": {fetch: "0"}, "out of date": {fetch: "3", builds: true}, "failed fetch": {fetch: "1", fails: true}} {
		t.Run(name, func(t *testing.T) {
			lines := installFakeMachine(t, test.fetch)
			err := publish(context.Background(), "us-east-2", nil)
			if (err != nil) != test.fails || (ran(*lines, "signed-go-build publish") >= 0) != test.builds {
				t.Errorf("returned %v after %q", err, *lines)
			}
			// The digest is recorded only once the image is published.
			if test.builds && ran(*lines, "put-parameter --name /sealed-go-linux-build/builder-digest --value sha256:") < ran(*lines, "signed-go-build publish") {
				t.Errorf("ran %q", *lines)
			}
		})
	}
}
