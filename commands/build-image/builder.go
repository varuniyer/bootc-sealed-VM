package main

import "os"

// These are the fetched builder image and the directory that it is mounted on, under the working directory.
const (
	builderImage = "builder.erofs"
	builderTree  = "builder-tree"
)

// mountBuilder fetches the builder that publish-builder signed, only under the builder key's signature and only
// when this build's Go release built it, and mounts it.
func (b *build) mountBuilder() error {
	if err := run("signed-go-build", "fetch", "-region", os.Getenv("AWS_DEFAULT_REGION"), "-bucket", b.builderBucket, "-key", b.key("BUILDER_KEY"),
		"-name", "source-builder", "-version", "go="+b.goVersion, builderImage); err != nil {
		return err
	}
	if err := os.Mkdir(builderTree, 0o755); err != nil {
		return err
	}
	return run("mount", "-t", "erofs", "-o", "ro,loop", builderImage, builderTree)
}
