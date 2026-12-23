#!/usr/bin/env bash
set -euo pipefail

source /fetch-url.sh
dnf install -y --setopt=install_weak_deps=False golang git-core
tag=$1
git clone -q --depth 1 --branch "$tag" https://github.com/caddyserver/caddy /caddy
# allowed_signers holds the SSH keys Caddy's maintainers sign release tags with.
git -C /caddy -c gpg.ssh.allowedSignersFile=/allowed_signers verify-tag "$tag"

# The release binary names its Go version here and is the compile's reference at the end.
mkdir /release
fetch_url -o /tmp/caddy.tar.gz "https://github.com/caddyserver/caddy/releases/download/$tag/caddy_${tag#v}_linux_arm64.tar.gz"
tar -xzf /tmp/caddy.tar.gz -C /release caddy
go_version=$(go version /release/caddy | cut -d' ' -f2)
# Caddy's release workflow takes Go from a list that gains each Go release up to 21 h 31 min late (read 2026-12-07).
# Caddy's release binary therefore names the newest patch release of its minor line at the signed tag's date, or
# the one before it while the newest is under 24 hours old. Go dates each release by its tag's commit.
tag_time=$(git -C /caddy for-each-ref --format='%(taggerdate:unix)' "refs/tags/$tag")
git init -q /go-tags
git -C /go-tags fetch -q --depth 1 --no-tags --filter=tree:0 https://go.googlesource.com/go "refs/tags/${go_version%.*}.*:refs/tags/${go_version%.*}.*"
accepted_go_versions=$(git -C /go-tags for-each-ref --sort=version:refname --format='%(committerdate:unix) %(refname:short)' |
    awk -v tag_time="$tag_time" -v limit="$((24 * 60 * 60))" '$1 <= tag_time {before = preceding; newest = $2; newest_time = $1} {preceding = $2} END {print newest; if (tag_time - newest_time < limit) print before}')
if ! grep -qxF "$go_version" <<< "$accepted_go_versions"; then
    echo "$tag names $go_version, and the date of its tag admits only ${accepted_go_versions//$'\n'/ and }." >&2
    exit 1
fi
# The compiler that built the release is the one that reproduces its binary, so the compile runs upstream's
# Go of the release's version, which install-go.sh accepts only under Google's signature. hash -r makes
# bash find go on the new PATH.
bash /install-go.sh "$go_version"
export PATH=/go/bin:$PATH CGO_ENABLED=0 GOTOOLCHAIN=local
hash -r

# Caddy's release builds a module that requires Caddy at the tag, inside the checkout, which stamps
# the commit into the binary. Caddy's .gitignore lists caddy-build, so Go stamps the checkout as
# unmodified. .goreleaser.yml holds these steps and flags.
mkdir /caddy/caddy-build
cd /caddy/caddy-build
cp ../cmd/caddy/main.go .
go mod init caddy
go mod edit -require="github.com/caddyserver/caddy/v2@$tag"
go mod tidy
# The module proxy's copy of Caddy must equal the signed checkout, and the tag's go.sum must pin
# every other module the compile takes.
proxy_module_directory=$(go list -m -f '{{.Dir}}' github.com/caddyserver/caddy/v2)
diff -r --exclude=.git --exclude=caddy-build /caddy "$proxy_module_directory"
if grep -vxFf /caddy/go.sum go.sum | grep -v "^github.com/caddyserver/caddy/v2 $tag"; then exit 1; fi
tags=nobadger,nomysql,nopgx
go build -trimpath -mod=readonly -ldflags '-s -w' -tags "$tags" -o /build/caddy
# A binary from the signed tag that equals the release binary shows the release came from that tag.
cmp /build/caddy /release/caddy

# The newest Go builds confined's generator, whose modules can require a newer Go than Caddy's release, and the
# generator reads Caddy under the Go and the tags of its compile.
/go-release/bin/go -C /confined-generator build -o /tmp/generator/ ./go-system-calls
GOFLAGS="-trimpath -tags=$tags" /tmp/generator/go-system-calls . > /build/caddy-system-calls.list
