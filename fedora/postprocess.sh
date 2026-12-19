#!/usr/bin/env bash
set -euo pipefail

# rpm-ostree runs this inside the composed tree.

# The vendor home.conf asks tmpfiles to create /home and /srv on the read-only root.
rm -f /usr/lib/tmpfiles.d/home.conf
mkdir -p /usr/lib/systemd/system/local-fs.target.wants
ln -sf ../tmp.mount /usr/lib/systemd/system/local-fs.target.wants/tmp.mount
