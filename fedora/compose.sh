#!/usr/bin/env bash
set -euo pipefail

# This script runs in the fedora-compose stage and writes the fedora-base stage's tree to /target-rootfs.
. /etc/os-release
# rpm-ostree trusts every key the builder holds, not only the one a repository names, so only this
# release's key stays.
find /usr/share/pki/rpm-gpg -mindepth 1 ! -name "RPM-GPG-KEY-fedora-$VERSION_ID-primary" -delete
createrepo_c -q /rebuilt-rpms
rpm-ostree compose rootfs --source-root=/ /fedora/manifest.yaml /target-rootfs
# Only the rebuilt repository's packages carry no signature, so a signed package built from a source
# under /fedora/rebuilt came from Rawhide. The build rebuilds only those sources, PGDG's, and
# bootc's, so an unsigned package built from any other source came from no rebuild.
installed=$(rpm --root=/target-rootfs -qa --qf '%{SOURCERPM} %{NAME} %{OPENPGP:pgpsig}\n')
while read -r source_rpm package signature; do
    source_name=${source_rpm%-*-*.src.rpm}
    if [ -d "/fedora/rebuilt/$source_name" ]; then
        if [ "$signature" != '(none)' ]; then
            echo "$package, built from $source_rpm, came from Rawhide and not from the rebuilt repository." >&2
            exit 1
        fi
    elif [ "$signature" = '(none)' ] && [ "$source_name" != postgresql19 ] && [ "$source_name" != bootc ]; then
        echo "$package, built from $source_rpm, carries no signature, and the build rebuilds no such source." >&2
        exit 1
    fi
done <<< "$installed"
# bootc expects /var/run and /var/tmp in the image. /root links to /var/roothome, which the stages
# that run as root need before tmpfiles creates it at boot.
ln -s ../run /target-rootfs/var/run
mkdir -m 0700 /target-rootfs/var/roothome
[ -d /target-rootfs/var/tmp ] || mkdir -m 1777 /target-rootfs/var/tmp
# rpm-ostree leaves the tree's root directory without access for other users.
chmod a+rx /target-rootfs
