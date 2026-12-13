#!/usr/bin/env bash
set -euo pipefail

# This script downloads Rawhide's source RPM of each package under /rebuilt to /source-rpms/<name>. dnf download
# checks no package signature, so rpmkeys checks each source RPM against the release's key alone.
. /etc/os-release
mkdir /rpmkeys
rpmkeys --dbpath /rpmkeys --import "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-$VERSION_ID-primary"
for package_directory in /rebuilt/*; do
    dnf -y -q download --source --repo=rawhide-source --destdir "/source-rpms/${package_directory##*/}" "${package_directory##*/}"
done
rpmkeys --dbpath /rpmkeys --define '_pkgverify_level all' --checksig /source-rpms/*/*.src.rpm
