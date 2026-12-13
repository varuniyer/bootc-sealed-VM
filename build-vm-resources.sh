#!/usr/bin/env bash
set -euo pipefail

# This script compiles the vm-resources binary in Red Hat's Go image and writes it to ./vm-resources. This
# machine supplies only bash and Podman.
run_directory=$(mktemp -d -p "${XDG_RUNTIME_DIR:?}")
trap 'rm -r "$run_directory"' EXIT
# Sigstore attachments carry Red Hat's signature on the Go image, which base-image-policy.json
# requires. Podman reads registries.d only from its configuration directory, so the pull takes one
# made for this run.
mkdir -p "$run_directory/containers/registries.d"
cp containers/sigstore-attachments.yaml "$run_directory/containers/registries.d/"
XDG_CONFIG_HOME=$run_directory podman pull -q --signature-policy containers/base-image-policy.json registry.access.redhat.com/ubi10/go-toolset:latest >/dev/null
# podman build also commits the stage as an image, which nothing uses.
image_id=$(podman build -q --layers=false --pull=never --target vm-resources-binary --output "$PWD" -f Containerfile .)
podman rmi "$image_id" >/dev/null
