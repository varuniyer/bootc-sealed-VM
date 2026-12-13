#!/usr/bin/env bash
set -euo pipefail
source /fetch-url.sh
source /rebuild-rpm.sh

# This script rebuilds PGDG's latest PostgreSQL 19 source RPM, which PGDG builds for x86_64 alone, and writes the
# packages the image installs to /rebuilt-rpms. PGDG publishes no Rawhide directory, so the source
# RPM comes from the newest Fedora release in PGDG's index.
pgdg_release=$(fetch_url https://download.postgresql.org/pub/repos/yum/srpms/19/fedora/ | grep -o 'fedora-[0-9]*-x86_64' | cut -d- -f2 | sort -n | tail -1)
dnf -y -q download --source --repo=pgdg19-source --releasever="$pgdg_release" --destdir /srpm postgresql19
# dnf download checks no package signature, so rpmkeys checks the source RPM against PGDG's key alone.
mkdir /rpmkeys
rpmkeys --dbpath /rpmkeys --import /etc/pki/rpm-gpg/PGDG-RPM-GPG-KEY-Fedora
rpmkeys --dbpath /rpmkeys --define '_pkgverify_level all' --checksig /srpm/*.src.rpm
rpm -i /srpm/*.src.rpm
# The image installs only the client and server, so the rebuild leaves out the JIT, the procedural
# languages, and the TAP tests. It keeps the test package, without which rpmbuild stops on the
# regression tests' unpackaged translations. PGDG's build system defines pgmajorversion for the spec.
rebuild_rpm ~/rpmbuild/SPECS/*.spec --define 'pgmajorversion 19' --define 'llvm 0' --define 'plperl 0' --define 'plpython3 0' --define 'pltcl 0' --define 'enabletaptests 0'
mkdir /rebuilt-rpms
cp ~/rpmbuild/RPMS/*/postgresql19-19*.rpm ~/rpmbuild/RPMS/*/postgresql19-server-19*.rpm ~/rpmbuild/RPMS/*/postgresql19-libs-19*.rpm /rebuilt-rpms/
