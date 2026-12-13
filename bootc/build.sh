#!/usr/bin/env bash
set -euo pipefail
source /rebuild-rpm.sh

# This script builds bootc's RPM from the release archives whose provenance build-and-publish.sh verified, with the
# spec the source archive carries, whose Version line holds a placeholder.
vendor_archive=$(echo /bootc-*-vendor.tar.zstd)
version=${vendor_archive#/bootc-}
version=${version%-vendor.tar.zstd}
mkdir -p ~/rpmbuild/SOURCES
cp "/bootc-$version.tar.zstd" "$vendor_archive" ~/rpmbuild/SOURCES/
tar --zstd -xOf "/bootc-$version.tar.zstd" "bootc-$version/contrib/packaging/bootc.spec" | sed "s/^Version: .*/Version: $version/" > /bootc.spec
rebuild_rpm /bootc.spec
mkdir /rebuilt-rpms
cp ~/rpmbuild/RPMS/*/"bootc-$version"-*.rpm /rebuilt-rpms/
