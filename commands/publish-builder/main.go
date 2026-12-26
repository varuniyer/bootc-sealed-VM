// Command publish-builder builds the source-builder stage, publishes its tree as an EROFS image signed with the
// builder key, and records the image's digest (see Builder Publishing in docs/architecture.md). It runs from
// commands/ on a publisher instance, with the region and the repositories to clone as arguments.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"commands"
	"commands/buildstage"
	"commands/codecommit"
	"commands/execute"
)

var clone = codecommit.Clone

func publish(ctx context.Context, region string, repositories []string) error {
	if err := clone(region, repositories); err != nil {
		return err
	}
	if err := os.Chdir(".."); err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	text, err := os.ReadFile("settings.json")
	if err != nil {
		return err
	}
	settings, ok := commands.Settings(string(text))
	if !ok {
		return errors.New("settings.json holds a value that is no string, integer, or array of strings")
	}
	if err := os.Setenv("AWS_DEFAULT_REGION", region); err != nil {
		return err
	}
	goVersion, err := os.ReadFile("go-version")
	if err != nil {
		return err
	}
	goCommand := execute.GoDirectory + "/go"
	for _, commandLine := range append(buildstage.CompileCommands(goCommand, "/root/project-sources/confined"),
		[]string{goCommand, "-C", "/root/signed-go-build", "build", "-o", "/usr/local/bin/signed-go-build", "."}) {
		if err := execute.Run(exec.CommandContext(ctx, commandLine[0], commandLine[1:]...)); err != nil {
			return err
		}
	}
	output := func(commandLine ...string) (string, error) {
		return execute.TrimmedOutput(exec.CommandContext(ctx, commandLine[0], commandLine[1:]...))
	}
	stage := func(arguments ...string) (string, error) {
		return output(buildstage.CommandLine(root, arguments...)...)
	}

	// The builder's inputs are the toolchain's releases, the UBI image's packages, the CA certificates' module, and
	// the files that build it.
	releases, err := output(goCommand, "-C", "commands", "run", "./build-toolchain", "versions")
	if err != nil {
		return err
	}
	// The UBI image's package database changes with its packages.
	if _, err := stage("-output", "/usr/lib/sysimage/rpm/rpmdb.sqlite:ubi-packages", "go-toolset"); err != nil {
		return err
	}
	packages, err := os.ReadFile("ubi-packages/rpmdb.sqlite")
	if err != nil {
		return err
	}
	roots, err := output(goCommand, "-C", "ca-bundle", "list", "-m", "-f", "{{.Version}}", "golang.org/x/crypto/x509roots/fallback@latest")
	if err != nil {
		return err
	}
	compiled, err := output(goCommand, "-C", "commands", "list", "-deps", "-f",
		`{{if not .Standard}}{{range .GoFiles}}{{$.Dir}}{{"/"}}{{.}}{{"\n"}}{{end}}{{end}}`, "./build-toolchain")
	if err != nil {
		return err
	}
	var files []string
	for _, file := range strings.Fields(compiled) {
		relative, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		files = append(files, relative)
	}
	for _, directory := range []string{"build-stage", "signing-keys", "ca-bundle"} {
		if err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			files = append(files, path)
			return nil
		}); err != nil {
			return err
		}
	}
	inputs := sha256.New()
	fmt.Fprintf(inputs, "%s\n%x\n%s\n", releases, sha256.Sum256(packages), roots)
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		fmt.Fprintf(inputs, "%s %x\n", file, sha256.Sum256(content))
	}

	store := []string{"-region", region, "-bucket", os.Getenv("BUILDER_BUCKET"), "-key", settings["BUILDER_KEY"], "-name", "source-builder",
		"-version", "go=" + strings.TrimSpace(string(goVersion)), "-version", "inputs=" + hex.EncodeToString(inputs.Sum(nil))}
	_, err = output(slices.Concat([]string{"signed-go-build", "fetch"}, store, []string{"published.erofs"})...)
	if err == nil {
		fmt.Println("publish-builder: the published builder has these inputs")
		return nil
	}
	// signed-go-build fetch exits with 3 for a build that is missing or has other versions.
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 3 {
		return err
	}
	// The image is made from a copy of the tree, which holds only the stage's own files.
	if _, err := stage("-output", "/:builder-tree", "source-builder"); err != nil {
		return err
	}
	if err := os.Mkdir("builder-output", 0o755); err != nil {
		return err
	}
	if _, err := stage("-in", "source-builder", "-bind", "builder-tree:/builder", "-bind-writable", "builder-output:/output", "--",
		"mkfs.erofs", "/output/builder.erofs", "/builder"); err != nil {
		return err
	}
	image := "builder-output/builder.erofs"
	commit, err := output("git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if _, err := output(slices.Concat([]string{"signed-go-build", "publish"}, store, []string{"-commit", commit, image})...); err != nil {
		return err
	}
	file, err := os.Open(image)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return err
	}
	fmt.Println("publish-builder: published the builder of commit", commit)
	// A new value of the parameter starts a build.
	_, err = output("aws", "ssm", "put-parameter", "--name", settings["BUILD_PARAMETER_PATH"]+settings["BUILDER_DIGEST_PARAMETER"],
		"--value", "sha256:"+hex.EncodeToString(digest.Sum(nil)), "--type", "String", "--overwrite")
	return err
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	var err error
	switch {
	case runtime.GOARCH != "arm64":
		err = errors.New("the builder is an arm64 image, so this runs on arm64")
	case len(os.Args) < 3:
		err = errors.New("usage: publish-builder <region> <directory>=<repository> ...")
	default:
		err = publish(ctx, os.Args[1], os.Args[2:])
	}
	if err != nil {
		os.Stderr.WriteString("publish-builder: " + err.Error() + "\n")
		os.Exit(1)
	}
}
