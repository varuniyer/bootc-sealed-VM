#!/usr/bin/env bash
set -euo pipefail
export PATH=/go/bin:$PATH GOTOOLCHAIN=local CGO_ENABLED=0
# A server's module stands at its project's root, and an init's in the project's init/.
shopt -s nullglob
servers=(/project-sources/*/go.mod)
inits=(/project-sources/*/init/go.mod)
if [ "$1" = test ]; then
    export HOME=/tmp/home
    # The tests run as nobody, which leaves the builder's tools intact, and confined's tests that
    # mount /proc for a PID namespace, which podman build refuses, skip.
    install -d -o nobody -g nobody "$HOME"
    chown -R nobody:nobody /project-sources
    as_nobody=(setpriv --reuid=nobody --regid=nobody --clear-groups --no-new-privs)
    for module in "${inits[@]}" "${servers[@]}"; do
        cd "${module%/go.mod}"
        unformatted=$("${as_nobody[@]}" gofmt -l .)
        [ -z "$unformatted" ] || { echo "gofmt would change in ${module%/go.mod}: $unformatted"; exit 1; }
        "${as_nobody[@]}" go vet ./...
        "${as_nobody[@]}" go test -timeout 30m ./...
    done
else
    # The servers and the init import only Go's standard library, so the compile runs with module
    # downloads off and fails when one needs another module.
    export GOPROXY=off GOFLAGS='-trimpath -buildvcs=false'
    for init in "${inits[@]}"; do
        project=${init#/project-sources/} && project=${project%%/*}
        mkdir -p "/build/$project"
        cd "${init%/go.mod}"
        go build -o "/build/$project/" ./...
    done
    for server in "${servers[@]}"; do
        cd "${server%/go.mod}"
        project=${server#/project-sources/}
        go build -o "/build/${project%/go.mod}" .
    done
fi
