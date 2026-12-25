// Package ubigo pulls Red Hat's Go image, which the stages that run before the builder start from.
package ubigo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"commands/execute"
)

// WriteSigstoreAttachments writes the registries.d file under which a podman whose XDG_CONFIG_HOME is directory
// looks for each image's sigstore signature. Podman reads registries.d only from that configuration directory.
func WriteSigstoreAttachments(directory string) error {
	registries := filepath.Join(directory, "containers/registries.d")
	if err := os.MkdirAll(registries, 0o700); err != nil {
		return err
	}
	attachments, err := os.ReadFile("containers/sigstore-attachments.yaml")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(registries, "sigstore-attachments.yaml"), attachments, 0o600)
}

// Pull pulls the image only under Red Hat's sigstore signature and returns its ID. The working directory holds
// containers/.
func Pull(ctx context.Context) (string, error) {
	configurationDirectory, err := os.MkdirTemp("", "ubigo")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(configurationDirectory)
	if err := WriteSigstoreAttachments(configurationDirectory); err != nil {
		return "", err
	}
	pull := exec.CommandContext(ctx, "podman", "pull", "-q", "--signature-policy", "containers/base-image-policy.json", "registry.access.redhat.com/ubi10/go-toolset:latest")
	pull.Env = append(os.Environ(), "XDG_CONFIG_HOME="+configurationDirectory)
	return execute.Output(pull)
}
