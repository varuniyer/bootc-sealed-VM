#!/bin/bash
# This script unpacks into /go the Go release that go-version names, only under Google's signature, and gives an empty
# or missing go-version go.dev's newest release. It runs from the repository's root, before
# the instance has Go.
set -euo pipefail
if [[ ! -s go-version ]]; then
    newest=$(curl -sSf 'https://go.dev/VERSION?m=text')
    echo "${newest%%$'\n'*}" >go-version
fi
version=$(<go-version)
directory=$(mktemp -d)
for suffix in tar.gz tar.gz.asc; do
    curl -sSfL -o "$directory/go.$suffix" "https://dl.google.com/go/$version.linux-arm64.$suffix"
done
gpg --homedir "$directory" --batch --quiet --import google-linux-signing-key.pub
# gpg reports GOODSIG only for a signature whose key and signature are unexpired and unrevoked, and a failed run
# reports none.
status=$(gpg --homedir "$directory" --batch --status-fd 1 --verify "$directory/go.tar.gz.asc" "$directory/go.tar.gz")
[[ $status == *'[GNUPG:] GOODSIG '* ]]
tar -C / -xzf "$directory/go.tar.gz"
# The signature covers the archive's bytes alone, so the archive must state the release that was asked for.
unpacked=$(head -n 1 /go/VERSION)
[[ $unpacked == "$version" ]]
# SELinux lets systemd execute a program that is labeled bin_t.
chcon -R -t bin_t /go/bin /go/pkg/tool
