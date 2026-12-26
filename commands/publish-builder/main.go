// Command publish-builder pushes the source-builder stage's image to ECR, signs it with the builder key, and
// records its digest (see Builder Publishing in docs/architecture.md). It runs on arm64, as in
// go -C commands run ./publish-builder.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	"commands/builder"
	"commands/execute"
	"commands/kmskey"
	"commands/ubigo"
)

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
	parameter := settings["BUILD_PARAMETER_PATH"] + settings["BUILDER_DIGEST_PARAMETER"]
	// The query prints the digest, or nothing while the parameter is absent.
	values, err := execute.TrimmedOutput(exec.Command("aws", "ssm", "get-parameters", "--names", parameter, "--query", "Parameters[].Value", "--output", "text"))
	if err != nil {
		return err
	}
	recorded := strings.Fields(values)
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
	tag := "inputs-" + hex.EncodeToString(inputs.Sum(nil))[:32]

	repository, err := builder.FetchRepository()
	if err != nil {
		return err
	}
	for _, digest := range recorded {
		tags, err := execute.TrimmedOutput(exec.Command("aws", "ecr", "describe-images", "--repository-name", builder.RepositoryName,
			"--query", "imageDetails[?imageDigest=='"+digest+"'].imageTags[]", "--output", "text"))
		if err != nil {
			return err
		}
		if slices.Contains(strings.Fields(tags), tag) {
			fmt.Println("publish-builder: the recorded builder has these inputs,", tag)
			return nil
		}
	}
	if err := execute.Run(exec.CommandContext(ctx, "podman", "build", "--layers=false", "--pull=never", "--target", "source-builder",
		"-t", builder.LocalImage, "-f", "Containerfile", ".")); err != nil {
		return err
	}

	directory, err := os.MkdirTemp("", "publish-builder")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	if err := builder.Login(ctx, repository, directory); err != nil {
		return err
	}
	digestFile := filepath.Join(directory, "digest")
	if err := execute.Run(exec.CommandContext(ctx, "podman", "push", "--authfile", builder.AuthFile(directory), "--digestfile", digestFile,
		builder.LocalImage, repository+":"+tag)); err != nil {
		return err
	}
	digest, err := os.ReadFile(digestFile)
	if err != nil {
		return err
	}
	image := builder.Image(repository, string(digest))
	install := exec.CommandContext(ctx, "go", "install", "github.com/sigstore/cosign/v3/cmd/cosign@latest")
	install.Env = append(os.Environ(), "GOBIN="+directory, "CGO_ENABLED=0", "GOPROXY=https://proxy.golang.org", "GOSUMDB=sum.golang.org")
	if err := execute.Run(install); err != nil {
		return err
	}
	// Podman reads only cosign's legacy signature format, which these flags of cosign 3 write.
	sign := exec.CommandContext(ctx, filepath.Join(directory, "cosign"), "sign", "--yes", "--key", "awskms:///"+settings["BUILDER_KEY"],
		"--new-bundle-format=false", "--use-signing-config=false", "--tlog-upload=false", image)
	sign.Env = append(os.Environ(), "DOCKER_CONFIG="+directory)
	if err := execute.Run(sign); err != nil {
		return err
	}

	// Pulling under a signature policy verifies the signature as a reader of the builder does, before any reader
	// learns the digest.
	publicKey, err := kmskey.PublicPEM(settings["BUILDER_KEY"])
	if err != nil {
		return err
	}
	if err := builder.Pull(ctx, repository, image, publicKey, directory); err != nil {
		return err
	}
	if err := execute.Run(exec.CommandContext(ctx, "podman", "run", "--rm", "--network=none", "--mount", "type=image,source="+builder.LocalImage+",destination=/builder",
		"-v", directory+":/output:Z", builder.LocalImage, "mkfs.erofs", "/output/builder.erofs", "/builder")); err != nil {
		return err
	}
	signedGoBuild := filepath.Join(directory, "signed-go-build")
	if err := execute.Run(exec.CommandContext(ctx, "go", "-C", "/root/signed-go-build", "build", "-o", signedGoBuild, ".")); err != nil {
		return err
	}
	instanceGo, err := execute.TrimmedOutput(exec.CommandContext(ctx, "go", "env", "GOVERSION"))
	if err != nil {
		return err
	}
	commit, err := execute.TrimmedOutput(exec.CommandContext(ctx, "git", "rev-parse", "HEAD"))
	if err != nil {
		return err
	}
	fmt.Println("publish-builder: publishing the builder of commit", commit)
	if err := execute.Run(exec.CommandContext(ctx, signedGoBuild, "publish", "-region", settings["REGION"], "-bucket", os.Getenv("BUILDER_BUCKET"),
		"-key", settings["BUILDER_KEY"], "-name", "source-builder", "-commit", commit, "-version", "go="+instanceGo,
		"-version", "inputs="+strings.TrimPrefix(tag, "inputs-"), filepath.Join(directory, "builder.erofs"))); err != nil {
		return err
	}
	if err := execute.Run(exec.Command("aws", "ssm", "put-parameter", "--name", parameter, "--value", string(digest), "--type", "String", "--overwrite")); err != nil {
		return err
	}
	fmt.Println("publish-builder published the image", image)
	return nil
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
