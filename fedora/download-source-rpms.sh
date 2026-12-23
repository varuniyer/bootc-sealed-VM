#!/usr/bin/env bash
set -euo pipefail

# This script downloads the source RPM of each package under /rebuilt to /source-rpms/<name>. The kernel's source RPM
# comes from the released Fedora $1, which packages kernel.org's stable releases. Every other comes from Rawhide.
. /etc/os-release
source /verify-source-rpm.sh
for package_directory in /rebuilt/*; do
    name=${package_directory##*/}
    [ "$name" = kernel ] || dnf -y -q download --source --repo=rawhide-source --destdir "/source-rpms/$name" "$name"
done
import_source_rpm_key "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-$VERSION_ID-primary"
verify_source_rpm /source-rpms/*/*.src.rpm
dnf -y -q download --source --releasever="$1" --repo=fedora-source --repo=updates-source --repo=updates-testing-source --destdir /source-rpms/kernel kernel
# Each release's key signs its own packages, so the kernel's check holds that release's key alone.
rm -r /rpmkeys
import_source_rpm_key "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-$1-primary"
verify_source_rpm /source-rpms/kernel/*.src.rpm
