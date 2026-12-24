#!/usr/bin/env bash
set -euo pipefail

source /fetch-url.sh
dnf install -y --setopt=install_weak_deps=False golang git-core
tag=$1
git clone -q --depth 1 --branch "$tag" https://github.com/caddyserver/caddy /caddy
git -C /caddy -c gpg.ssh.allowedSignersFile=/allowed_signers verify-tag "$tag"

mkdir /release
fetch_url -o /tmp/caddy.tar.gz "https://github.com/caddyserver/caddy/releases/download/$tag/caddy_${tag#v}_linux_arm64.tar.gz"
tar -xzf /tmp/caddy.tar.gz -C /release caddy
go_version=$(go version /release/caddy | cut -d' ' -f2)
tag_time=$(git -C /caddy for-each-ref --format='%(taggerdate:unix)' "refs/tags/$tag")
git init -q /go-tags
git -C /go-tags fetch -q --depth 1 --no-tags --filter=tree:0 https://go.googlesource.com/go "refs/tags/${go_version%.*}.*:refs/tags/${go_version%.*}.*"
accepted_go_versions=$(git -C /go-tags for-each-ref --sort=version:refname --format='%(committerdate:unix) %(refname:short)' |
    awk -v tag_time="$tag_time" -v limit="$((24 * 60 * 60))" '$1 <= tag_time {before = preceding; newest = $2; newest_time = $1} {preceding = $2} END {print newest; if (tag_time - newest_time < limit) print before}')
if ! grep -qxF "$go_version" <<< "$accepted_go_versions"; then
    echo "$tag names $go_version, and the date of its tag admits only ${accepted_go_versions//$'\n'/ and }." >&2
    exit 1
fi
bash /install-go.sh "$go_version"
export PATH=/go/bin:$PATH CGO_ENABLED=0 GOTOOLCHAIN=local
hash -r

mkdir /caddy/caddy-build
cd /caddy/caddy-build
cp ../cmd/caddy/main.go .
go mod init caddy
go mod edit -require="github.com/caddyserver/caddy/v2@$tag"
go mod tidy
proxy_module_directory=$(go list -m -f '{{.Dir}}' github.com/caddyserver/caddy/v2)
diff -r --exclude=.git --exclude=caddy-build /caddy "$proxy_module_directory"
if grep -vxFf /caddy/go.sum go.sum | grep -v "^github.com/caddyserver/caddy/v2 $tag"; then exit 1; fi
tags=nobadger,nomysql,nopgx
go build -trimpath -mod=readonly -ldflags '-s -w' -tags "$tags" -o /build/caddy
cmp /build/caddy /release/caddy

/go-release/bin/go -C /confined-generator build -o /tmp/generator/ ./go-system-calls
GOFLAGS="-trimpath -tags=$tags" /tmp/generator/go-system-calls . > /build/caddy-system-calls.list
