#!/usr/bin/env bash
# Runs each project's check.sh on a test instance. $1 is the log bucket, in which the verdict of the build run $2
# names the tested sources. The build of the same run publishes only on a passed verdict.
set -euo pipefail
source "$PWD/fetch-url.sh"
source "$PWD/sources-hash.sh"
# This second reading of go.dev is deliberate, because the instance takes nothing from the build instance.
# The hash names the release, so one that lands between the two reads fails the build.
go_version=$(fetch_url 'https://go.dev/VERSION?m=text' | head -n 1)
tested_hash=$(sources_hash "$go_version" . /root/project-sources/*)

# Every exit records a verdict, so a failed run also ends the build's wait.
verdict=failed
trap 'aws s3api put-object --bucket "$1" --key "test-verdicts/$2/$tested_hash-$verdict" >/dev/null' EXIT

bash "$PWD/install-go.sh" "$go_version"
export PATH=/go/bin:$PATH GOTOOLCHAIN=local
# The checks run at the same time and may change their clones, so each takes its own copies.
declare -A checks
for clone in /root/project-sources/*; do
    project=${clone##*/}
    mkdir -p "/root/checks/$project"
    cp -a "$clone" "/root/checks/$project/"
    [ "$project" = confined ] || cp -a /root/project-sources/confined "/root/checks/$project/"
    bash "/root/checks/$project/$project/check.sh" "/root/checks/$project/confined" > "/root/checks/$project.log" 2>&1 &
    checks[$project]=$!
done
failed_projects=()
for project in "${!checks[@]}"; do
    wait "${checks[$project]}" || failed_projects+=("$project")
    echo "== $project"
    cat "/root/checks/$project.log"
done
if ((${#failed_projects[@]})); then
    echo "The checks of ${failed_projects[*]} failed."
    exit 1
fi
verdict=passed
