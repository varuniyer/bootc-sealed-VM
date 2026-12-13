#!/usr/bin/env bash
set -euo pipefail

# install-go.sh unpacks upstream's Go of the version $1, such as go1.27.5, into /go, and accepts its
# archive only under Google's signature, whose key lies beside this script.
script_directory=${BASH_SOURCE[0]%/*}
source "$script_directory/fetch-url.sh"
go_archive=$1.linux-arm64.tar.gz
fetch_url --output-dir /tmp -O "https://go.dev/dl/$go_archive" -O "https://go.dev/dl/$go_archive.asc"
gpg --dearmor < "$script_directory/google-linux-signing-key.pub" > /tmp/google.gpg
gpgv --keyring /tmp/google.gpg "/tmp/$go_archive.asc" "/tmp/$go_archive"
tar -xzf "/tmp/$go_archive" -C /
