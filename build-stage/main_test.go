package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCopyMergesAndKeepsLinks(t *testing.T) {
	source, target, outside := t.TempDir(), t.TempDir(), t.TempDir()
	// must stops the test when its setup fails, which would otherwise let an assertion pass.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"bin/tool": "new", "etc/file": "f"} {
		must(os.MkdirAll(filepath.Join(source, filepath.Dir(name)), 0o755))
		must(os.WriteFile(filepath.Join(source, name), []byte(content), 0o750))
	}
	must(os.Link(filepath.Join(source, "etc/file"), filepath.Join(source, "etc/again")))
	must(os.MkdirAll(filepath.Join(target, "usr/bin"), 0o755))
	must(os.Symlink("usr/bin", filepath.Join(target, "bin")))
	// A link that leaves the tree is replaced, so that writes stay inside the tree.
	must(os.Symlink(outside, filepath.Join(target, "etc")))
	sourceRoot, err := os.OpenRoot(source)
	must(err)
	targetRoot, err := os.OpenRoot(target)
	must(err)
	if err := (copier{sourceRoot, targetRoot, &ownerIDs{os.Getuid(), os.Getgid()}, map[uint64]string{}}).copy(".", "."); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(target, "usr/bin/tool")); err != nil || string(content) != "new" {
		t.Errorf("usr/bin/tool: %q, %v", content, err)
	}
	var first, second syscall.Stat_t
	must(syscall.Stat(filepath.Join(target, "etc/file"), &first))
	must(syscall.Stat(filepath.Join(target, "etc/again"), &second))
	if first.Ino != second.Ino {
		t.Error("the hard link is two files")
	}
	entries, err := os.ReadDir(outside)
	must(err)
	if len(entries) != 0 {
		t.Error("a file landed outside the tree")
	}
}
