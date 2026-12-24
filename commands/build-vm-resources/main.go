// Command build-vm-resources compiles the vm-resources binary in Red Hat's Go image and writes it to the
// repository's root. It runs from commands/, as in go -C commands run ./build-vm-resources.
package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"commands/execute"
)

func build(ctx context.Context) error {
	if err := os.Chdir(".."); err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	runtimeDirectory := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDirectory == "" {
		return errors.New("XDG_RUNTIME_DIR must name the user's runtime directory")
	}
	configurationDirectory, err := os.MkdirTemp(runtimeDirectory, "build-vm-resources")
	if err != nil {
		return err
	}
	defer os.RemoveAll(configurationDirectory)
	// Sigstore attachments carry Red Hat's signature on the Go image, which base-image-policy.json requires. Podman
	// reads registries.d only from its configuration directory, so the pull takes one made for this run.
	registries := filepath.Join(configurationDirectory, "containers/registries.d")
	if err := os.MkdirAll(registries, 0o700); err != nil {
		return err
	}
	attachments, err := os.ReadFile("containers/sigstore-attachments.yaml")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(registries, "sigstore-attachments.yaml"), attachments, 0o600); err != nil {
		return err
	}
	pull := exec.CommandContext(ctx, "podman", "pull", "-q", "--signature-policy", "containers/base-image-policy.json", "registry.access.redhat.com/ubi10/go-toolset:latest")
	pull.Env, pull.Stdout = append(os.Environ(), "XDG_CONFIG_HOME="+configurationDirectory), io.Discard
	if err := execute.Run(pull); err != nil {
		return err
	}
	// podman build also commits the stage as an image, which this removes.
	image, err := execute.Output(exec.CommandContext(ctx, "podman", "build", "-q", "--layers=false", "--pull=never", "--target", "vm-resources-binary", "--output", root, "-f", "Containerfile.go-build", "."))
	if err != nil {
		return err
	}
	remove := exec.Command("podman", "rmi", strings.TrimRight(image, "\n"))
	remove.Stdout = io.Discard
	return execute.Run(remove)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := build(ctx); err != nil {
		os.Stderr.WriteString("build-vm-resources: " + err.Error() + "\n")
		os.Exit(1)
	}
}
