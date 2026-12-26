package main

import (
	"context"
	"os"
	"strings"

	"commands/builder"
	"commands/kmskey"
)

// pullBuilder pulls the builder whose digest publish-builder recorded, under the builder key's signature.
func (b *build) pullBuilder() error {
	digest, err := capture("aws", "ssm", "get-parameter", "--name", b.settings["BUILD_PARAMETER_PATH"]+b.settings["BUILDER_DIGEST_PARAMETER"], "--query", "Parameter.Value", "--output", "text")
	if err != nil {
		return err
	}
	repository, err := builder.FetchRepository()
	if err != nil {
		return err
	}
	publicKey, err := kmskey.PublicPEM(b.key("BUILDER_KEY"))
	if err != nil {
		return err
	}
	directory, err := os.MkdirTemp("", "builder")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	if err := builder.Login(context.Background(), repository, directory); err != nil {
		return err
	}
	image := builder.Image(repository, digest)
	if err := builder.Pull(context.Background(), repository, image, publicKey, directory); err != nil {
		return err
	}
	return run("podman", "tag", image, builder.LocalImage)
}

// builderTree links to the builder's mounted tree, under the working directory.
const builderTree = "builder-tree"

// mountBuilder pulls the builder and mounts its tree, which build-stage and the release's notes read.
func (b *build) mountBuilder() error {
	if err := b.pullBuilder(); err != nil {
		return err
	}
	mountPoint, err := capture("podman", "image", "mount", builder.LocalImage)
	if err != nil {
		return err
	}
	return os.Symlink(strings.TrimSpace(mountPoint), builderTree)
}
