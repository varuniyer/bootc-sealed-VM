package main

import (
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"commands/execute"
)

func TestMakeDataKeepsTheModesAndCompressesTheFilesystem(t *testing.T) {
	savedRun, savedImage, savedFilesystem := execute.Run, image, filesystem
	t.Cleanup(func() { execute.Run, image, filesystem = savedRun, savedImage, savedFilesystem })
	directory := t.TempDir()
	image, filesystem = filepath.Join(directory, "image"), filepath.Join(directory, "var.ext4")
	execute.Run = func(*exec.Cmd) error { return os.WriteFile(filesystem, []byte("filesystem"), 0o600) }
	if err := makeData(); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"root": os.ModeDir | 0o700, "tmp": os.ModeDir | os.ModeSticky | 0o777} {
		if info, err := os.Stat(filepath.Join(image, name)); err != nil || info.Mode() != mode {
			t.Errorf("%s: %v %v", name, info.Mode(), err)
		}
	}
	compressed, err := os.Open(filepath.Join(image, "usr/share/erofs-verity-image/var.ext4.gz"))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(compressed)
	if err != nil {
		t.Fatal(err)
	}
	if content, err := io.ReadAll(reader); err != nil || string(content) != "filesystem" {
		t.Errorf("the archive holds %q (%v)", content, err)
	}
}
