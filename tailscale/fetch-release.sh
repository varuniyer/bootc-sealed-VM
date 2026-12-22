#!/usr/bin/env bash
set -euo pipefail
source /fetch-url.sh

# This script unpacks the newest stable arm64 release of Tailscale to /tailscale. It accepts the
# archive only under a signing key that a root key in /distsign-roots.pem signed (Tailscale's distsign).
dnf -y -q install openssl
url=https://pkgs.tailscale.com
version=$(fetch_url "$url/stable/?mode=json" | script-utils member-text TarballsVersion)
# 1.106 is the first release whose handshake adds ML-KEM-768. The pattern also keeps text that
# bash would evaluate out of the arithmetic.
if ! [[ $version =~ ^([0-9]+)\.([0-9]+)\.[0-9]+$ ]] || ((BASH_REMATCH[1] < 1 || (BASH_REMATCH[1] == 1 && BASH_REMATCH[2] < 106))); then
    echo "Tailscale $version is no release from 1.106 on"
    exit 1
fi
name=tailscale_${version}_arm64
cd /tmp
for path in distsign.pub distsign.pub.sig "stable/$name.tgz" "stable/$name.tgz.sig"; do fetch_url -o "${path##*/}" "$url/$path"; done

# verify_under_any_key succeeds when one key of the PEM bundle $1 signed the file $2 with $3. A
# bundle holds raw Ed25519 keys, which take the SubjectPublicKeyInfo prefix that openssl reads.
verify_under_any_key() {
    local key
    while read -r key; do
        [[ $key != -----* ]] || continue
        { printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; base64 -d <<< "$key"; } > key.der
        ! openssl pkeyutl -verify -pubin -keyform DER -inkey key.der -rawin -in "$2" -sigfile "$3" >/dev/null 2>&1 || return 0
    done < "$1"
    echo "no key in $1 signed $2"
    return 1
}

verify_under_any_key /distsign-roots.pem distsign.pub distsign.pub.sig
# A file's signature covers its BLAKE2s-256 digest and then its length in 8 little-endian bytes.
openssl dgst -blake2s256 -binary "$name.tgz" > message
size=$(stat -c %s "$name.tgz")
for ((i = 0; i < 8; i++)); do
    # printf's %b takes a byte as three octal digits.
    byte=$((size & 255)) size=$((size >> 8))
    printf '%b' "\\0$((byte >> 6))$((byte >> 3 & 7))$((byte & 7))" >> message
done
verify_under_any_key distsign.pub message "$name.tgz.sig"
# The signature covers no file name, so the archive's directory ties its contents to the version.
mkdir /tailscale
tar -xzf "$name.tgz" -C /tailscale --strip-components=1 --no-same-owner "$name/tailscaled" "$name/tailscale"
