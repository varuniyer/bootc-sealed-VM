#!/usr/bin/env bash
set -euo pipefail
export PATH=/go/bin:$PATH GOTOOLCHAIN=local CGO_ENABLED=0
# A server's module stands at its project's root, and an init's in the project's init/.
shopt -s nullglob
servers=(/project-sources/*/go.mod)
inits=(/project-sources/*/init/go.mod)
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
