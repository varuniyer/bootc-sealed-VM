package main

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"

	"commands/execute"
)

func recordCommands(t *testing.T) *[][]string {
	saved := execute.Run
	t.Cleanup(func() { execute.Run = saved })
	var commands [][]string
	execute.Run = func(command *exec.Cmd) error {
		commands = append(commands, command.Args)
		return nil
	}
	return &commands
}

func TestEachTextFileGetsItsCopies(t *testing.T) {
	commands := recordCommands(t)
	t.Chdir(t.TempDir())
	if err := errors.Join(os.MkdirAll("public/publications", 0o755), os.Mkdir("cv", 0o755)); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"public/index.html", "public/CV.pdf", "public/publications/publications.tex"} {
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := renderAndCompress(); err != nil {
		t.Fatal(err)
	}
	_, gzipError := os.Stat("public/index.html.gz")
	_, moveError := os.Stat("cv/publications.tex")
	if _, err := os.Stat("public/CV.pdf.gz"); err == nil || gzipError != nil || moveError != nil || !slices.EqualFunc(*commands, [][]string{{"hugo", "build", "--minify"}, {"brotli", "public/index.html"}}, slices.Equal) {
		t.Errorf("ran %q; gzip %v, move %v, CV.pdf.gz %v", *commands, gzipError, moveError, err)
	}
}
