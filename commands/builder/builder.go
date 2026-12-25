// Package builder reaches the builder image in its ECR repository.
package builder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"commands/execute"
	"commands/ubigo"
)

const (
	RepositoryName = "sealed-go-linux-builder"
	// LocalImage is the builder's local name, which the Containerfile's later stages start from.
	LocalImage = "localhost/source-builder"
)

// FetchRepository returns the URI of the builder's ECR repository.
func FetchRepository() (string, error) {
	return execute.TrimmedOutput(exec.Command("aws", "ecr", "describe-repositories", "--repository-names", RepositoryName,
		"--query", "repositories[0].repositoryUri", "--output", "text"))
}

// AuthFile is the file in directory that Login writes, under the name that cosign reads in DOCKER_CONFIG.
func AuthFile(directory string) string { return filepath.Join(directory, "config.json") }

// Login signs in to the registry of repository, writing the password to AuthFile(directory).
func Login(ctx context.Context, repository, directory string) error {
	// The registry's password reaches podman on standard input.
	password, err := execute.TrimmedOutput(exec.Command("aws", "ecr", "get-login-password"))
	if err != nil {
		return err
	}
	login := exec.CommandContext(ctx, "podman", "login", "--authfile", AuthFile(directory), "--username", "AWS",
		"--password-stdin", strings.SplitN(repository, "/", 2)[0])
	login.Stdin = strings.NewReader(password)
	return execute.Run(login)
}

// Image is the name of the repository's image of digest.
func Image(repository, digest string) string { return repository + "@" + digest }

// Pull pulls image, one of repository, only under a signature of publicKey, after Login to directory. The
// working directory holds containers/.
func Pull(ctx context.Context, repository, image string, publicKey []byte, directory string) error {
	keyFile, policyFile := filepath.Join(directory, "builder.pub"), filepath.Join(directory, "policy.json")
	policy, err := json.Marshal(map[string]any{
		"default": []any{map[string]string{"type": "reject"}},
		"transports": map[string]any{"docker": map[string]any{repository: []any{map[string]any{
			"type": "sigstoreSigned", "keyPath": keyFile, "signedIdentity": map[string]string{"type": "matchRepository"}}}}},
	})
	if err != nil {
		return err
	}
	if err := errors.Join(ubigo.WriteSigstoreAttachments(directory),
		os.WriteFile(keyFile, publicKey, 0o600), os.WriteFile(policyFile, policy, 0o600)); err != nil {
		return err
	}
	pull := exec.CommandContext(ctx, "podman", "pull", "-q", "--authfile", AuthFile(directory), "--signature-policy", policyFile, image)
	pull.Env = append(os.Environ(), "XDG_CONFIG_HOME="+directory)
	return execute.Run(pull)
}
