#!/usr/bin/env bash
set -euo pipefail
source /fetch-url.sh
source /rebuild-rpm.sh

# This script rebuilds the one Fedora source RPM in /, which the fedora-source-rpms stage checked against
# Fedora's key, and writes its binary packages to /fedora-rpms. Fedora's key covers the spec and
# patches, and upstream's key in /rebuilt/<name> covers the archive that Fedora imported.
dnf -y -q install sequoia-sqv
source_rpm=$(echo /*.src.rpm)
name=$(rpm -qp --qf '%{NAME}' "$source_rpm")
version=$(rpm -qp --qf '%{VERSION}' "$source_rpm")
rpm -i "$source_rpm"
IFS=. read -r major minor _ <<< "$version"
signature_url=$(</rebuilt/"$name"/signature-url)
signature_url=${signature_url//@VERSION@/$version}
signature_url=${signature_url//@MAJOR_MINOR@/$major.$minor}
signature_url=${signature_url//@MAJOR@/$major}
signature=/tmp/${signature_url##*/}
fetch_url -o "$signature" "$signature_url"
# The signature names the file it covers. kernel.org and git.zx2c4.com sign the uncompressed tar
# of the archive that Fedora imports.
signed=~/rpmbuild/SOURCES/${signature_url##*/}
signed=${signed%.*}
if [ ! -f "$signed" ]; then
    if [ -f "$signed.xz" ]; then xz -dc "$signed.xz" > "$signed"; else gzip -dc "$signed.gz" > "$signed"; fi
fi
sqv --keyring "/rebuilt/$name/signing-keys.asc" "$signature" "$signed"
# Fedora's kernel spec merges its source file kernel-local over the configuration it builds.
[ ! -f "/rebuilt/$name/kernel-local" ] || cp "/rebuilt/$name/kernel-local" ~/rpmbuild/SOURCES/
# build-requirements names packages that the build needs and the spec leaves out.
[ ! -f "/rebuilt/$name/build-requirements" ] || dnf -y -q install $(<"/rebuilt/$name/build-requirements")
# Each line of rpm-macros defines one macro for the spec, as the switches of the kernel's build are.
macro_definitions=()
if [ -f "/rebuilt/$name/rpm-macros" ]; then
    while read -r macro_definition; do macro_definitions+=(--define "$macro_definition"); done < "/rebuilt/$name/rpm-macros"
fi
rebuild_rpm ~/rpmbuild/SPECS/*.spec "${macro_definitions[@]}"
mkdir /fedora-rpms
find ~/rpmbuild/RPMS -name '*.rpm' ! -name '*-debuginfo-*' ! -name '*-debugsource-*' -exec cp -t /fedora-rpms {} +
