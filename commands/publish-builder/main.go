// Command publish-builder publishes the source-builder stage's tree as an EROFS image signed with the builder
// key, and records the image's digest (see Builder Publishing in docs/architecture.md). It runs on arm64, as in
// go -C commands run ./publish-builder.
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
	"commands/execute"
	"commands/ubigo"
)

// builtImage is the name under which Podman keeps the built source-builder stage.
const builtImage = "localhost/source-builder"

func publish(ctx context.Context) error {
	if err := os.Chdir(".."); err != nil {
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
	if err := errors.Join(os.Setenv("AWS_REGION", settings["REGION"]), os.Setenv("AWS_DEFAULT_REGION", settings["REGION"])); err != nil {
		return err
	}
	// The go-release stage copies go-version, so the file must exist.
	goVersionFile, err := os.OpenFile("go-version", os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if err := goVersionFile.Close(); err != nil {
		return err
	}
	base, err := ubigo.Pull(ctx)
	if err != nil {
		return err
	}

	releases, err := execute.TrimmedOutput(exec.CommandContext(ctx, "go", "-C", "commands", "run", "./build-toolchain", "versions"))
	if err != nil {
		return err
	}
	roots, err := execute.TrimmedOutput(exec.Command("go", "-C", "ca-bundle", "list", "-m", "-f", "{{.Version}}", "golang.org/x/crypto/x509roots/fallback@latest"))
	if err != nil {
		return err
	}
	compiled, err := execute.TrimmedOutput(exec.Command("go", "-C", "commands", "list", "-deps", "-f",
		`{{if not .Standard}}{{range .GoFiles}}{{$.Dir}}{{"/"}}{{.}}{{"\n"}}{{end}}{{end}}`, "./build-toolchain"))
	if err != nil {
		return err
	}
	root, err := os.Getwd()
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
	for _, copied := range []string{"Containerfile", "signing-keys", "ca-bundle"} {
		if err := filepath.WalkDir(copied, func(path string, entry fs.DirEntry, err error) error {
			// The Mac's Finder writes these files, which are untracked.
			if err != nil || entry.IsDir() || entry.Name() == ".DS_Store" || strings.HasPrefix(entry.Name(), "._") {
				return err
			}
			files = append(files, path)
			return nil
		}); err != nil {
			return err
		}
	}
	inputs := sha256.New()
	fmt.Fprintf(inputs, "%s\n%s\n%s\n", releases, base, roots)
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		fmt.Fprintf(inputs, "%s %x\n", file, sha256.Sum256(content))
	}

	directory, err := os.MkdirTemp("", "publish-builder")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	signedGoBuild := filepath.Join(directory, "signed-go-build")
	if err := execute.Run(exec.CommandContext(ctx, "go", "-C", "/root/signed-go-build", "build", "-o", signedGoBuild, ".")); err != nil {
		return err
	}
	instanceGo, err := execute.TrimmedOutput(exec.CommandContext(ctx, "go", "env", "GOVERSION"))
	if err != nil {
		return err
	}
	store := []string{"-region", settings["REGION"], "-bucket", os.Getenv("BUILDER_BUCKET"), "-key", settings["BUILDER_KEY"], "-name", "source-builder",
		"-version", "go=" + instanceGo, "-version", "inputs=" + hex.EncodeToString(inputs.Sum(nil))}
	err = execute.Run(exec.CommandContext(ctx, signedGoBuild, slices.Concat([]string{"fetch"}, store, []string{filepath.Join(directory, "published.erofs")})...))
	if err == nil {
		fmt.Println("publish-builder: the published builder has these inputs")
		return nil
	}
	// signed-go-build fetch exits with 3 for a build that is missing or has other versions.
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 3 {
		return err
	}
	if err := execute.Run(exec.CommandContext(ctx, "podman", "build", "--layers=false", "--pull=never", "--target", "source-builder",
		"-t", builtImage, "-f", "Containerfile", ".")); err != nil {
		return err
	}
	if err := execute.Run(exec.CommandContext(ctx, "podman", "run", "--rm", "--network=none", "--mount", "type=image,source="+builtImage+",destination=/builder",
		"-v", directory+":/output:Z", builtImage, "mkfs.erofs", "/output/builder.erofs", "/builder")); err != nil {
		return err
	}
	image := filepath.Join(directory, "builder.erofs")
	commit, err := execute.TrimmedOutput(exec.CommandContext(ctx, "git", "rev-parse", "HEAD"))
	if err != nil {
		return err
	}
	fmt.Println("publish-builder: publishing the builder of commit", commit)
	if err := execute.Run(exec.CommandContext(ctx, signedGoBuild, slices.Concat([]string{"publish"}, store, []string{"-commit", commit, image})...)); err != nil {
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
	// A new value of the parameter starts a build.
	return execute.Run(exec.Command("aws", "ssm", "put-parameter", "--name", settings["BUILD_PARAMETER_PATH"]+settings["BUILDER_DIGEST_PARAMETER"],
		"--value", "sha256:"+hex.EncodeToString(digest.Sum(nil)), "--type", "String", "--overwrite"))
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	var err error
	switch {
	case len(os.Args) != 1:
		err = errors.New("usage: publish-builder")
	case runtime.GOARCH != "arm64":
		err = errors.New("the builder is an arm64 image, so this runs on arm64")
	default:
		err = publish(ctx)
	}
	if err != nil {
		os.Stderr.WriteString("publish-builder: " + err.Error() + "\n")
		os.Exit(1)
	}
}
