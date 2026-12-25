// Command build-vm-resources compiles the vm-resources binary in Red Hat's Go image and writes it to the
// repository's root. It runs from commands/, as in go -C commands run ./build-vm-resources.
package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"commands/execute"
	"commands/ubigo"
)

func build(ctx context.Context) error {
	if err := os.Chdir(".."); err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if _, err := ubigo.Pull(ctx); err != nil {
		return err
	}
	// podman build also commits the stage as an image, which this removes.
	image, err := execute.Output(exec.CommandContext(ctx, "podman", "build", "-q", "--layers=false", "--pull=never", "--target", "vm-resources-binary", "--output", root, "-f", "Containerfile", "."))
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
