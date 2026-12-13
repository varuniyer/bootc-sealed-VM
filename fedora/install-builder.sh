#!/usr/bin/env bash
set -euo pipefail

# This script installs the builder for Fedora release $1 from signed packages into a new directory and imports it
# as localhost/fedora-builder, so no container image enters the build. The build instance's dnf
# checks each package against its own copy of the release's key.
root=$(mktemp -d)
macros=$(mktemp -d)
trap 'rm -rf "$root" "$macros"' EXIT
# rpm runs sysusers scriptlets outside the new root, where an unprivileged run cannot enter
# rpm_script_t. The builder needs no SELinux labels, because the fedora-compose stage labels the
# tree it composes.
cp fedora/builder.rpmmacros "$macros/.rpmmacros"
HOME=$macros dnf5 -y -q --installroot="$root" --releasever="$1" --use-host-config --setopt=reposdir="$PWD/fedora" --repo=rawhide --setopt=install_weak_deps=0 --setopt=tsflags=nodocs \
    install dnf5 dnf5-plugins rpm-ostree rpm-build createrepo_c selinux-policy-targeted fedora-repos fedora-gpg-keys
# The builder holds fedora.repo alone, so every stage's tools come from the same repository as the
# image.
rm "$root"/usr/share/dnf5/repos.d/*.repo
cp fedora/fedora.repo "$root/etc/yum.repos.d/"
tar --numeric-owner -C "$root" -c . | podman import -q - localhost/fedora-builder >/dev/null
