#!/usr/bin/env bash
set -euo pipefail

source /fetch-url.sh
dnf install -y --setopt=install_weak_deps=False git-core python3
tag=$(fetch_latest_release_tag stalwartlabs/spam-filter)
git clone -q --depth 1 --branch "$tag" https://github.com/stalwartlabs/spam-filter /spam-filter
# The release tag is lightweight, so the signature is its commit's. spam-filter-allowed_signers holds
# the SSH key that the stalwart-labs GitHub account signs commits with.
git -C /spam-filter -c gpg.ssh.allowedSignersFile=/spam-filter-allowed_signers verify-commit HEAD
# The spam filter's release workflow runs this script, which writes spam-filter-rules.json.gz beside
# itself.
python3 -I /spam-filter/generate_rules_json.py
