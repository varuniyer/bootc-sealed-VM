package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"commands/execute"
)

func TestCompileSkipsARootModuleOfLibraryPackages(t *testing.T) {
	saved, savedSources, savedBuild := execute.Run, sourcesDirectory, buildDirectory
	t.Cleanup(func() { execute.Run, sourcesDirectory, buildDirectory = saved, savedSources, savedBuild })
	sourcesDirectory, buildDirectory = t.TempDir(), t.TempDir()
	// confined's root holds its check in a directory of its own, and its init in init/. library's root package is
	// a library.
	for file, content := range map[string]string{
		"confined/go.mod": "module confined\n", "confined/check/main.go": "package main\n",
		"confined/init/go.mod": "module init\n", "confined/init/main.go": "package main\n",
		"david/go.mod": "module david\n", "david/main.go": "package main\n",
		"library/go.mod": "module library\n", "library/library.go": "package library\n",
	} {
		path := filepath.Join(sourcesDirectory, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var compiled []string
	execute.Run = func(command *exec.Cmd) error {
		compiled = append(compiled, strings.TrimPrefix(command.Dir, sourcesDirectory+"/"))
		return nil
	}
	if err := compile(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(compiled, []string{"confined/init", "david"}) {
		t.Errorf("compiled %q", compiled)
	}
}
