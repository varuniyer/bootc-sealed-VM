package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallTakesTheFilesReleaseAfterTheFirstRead(t *testing.T) {
	savedNewest, savedInstallGo := newest, installGo
	t.Cleanup(func() { newest, installGo = savedNewest, savedInstallGo })
	answer, installed := "go1.27.5", []string{}
	newest = func() (string, error) { return answer, nil }
	installGo = func(version, _ string) error { installed = append(installed, version); return nil }
	file := filepath.Join(t.TempDir(), "go-version")
	if err := install([]string{file, "key"}); err != nil {
		t.Fatal(err)
	}
	answer = "go1.27.6"
	if err := install([]string{file, "key"}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(file)
	if err != nil || string(content) != "go1.27.5\n" || len(installed) != 2 || installed[1] != "go1.27.5" {
		t.Errorf("the file holds %q and installed %q (%v)", content, installed, err)
	}
}
