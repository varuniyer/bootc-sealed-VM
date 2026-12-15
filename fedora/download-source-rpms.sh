#!/usr/bin/env bash
set -euo pipefail

# This script downloads Rawhide's source RPM of each package under /rebuilt to /source-rpms/<name>.
. /etc/os-release
source /verify-source-rpm.sh
import_source_rpm_key "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-$VERSION_ID-primary"
for package_directory in /rebuilt/*; do
    dnf -y -q download --source --repo=rawhide-source --destdir "/source-rpms/${package_directory##*/}" "${package_directory##*/}"
done
verify_source_rpm /source-rpms/*/*.src.rpm
