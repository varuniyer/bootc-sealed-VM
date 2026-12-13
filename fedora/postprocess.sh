#!/usr/bin/env bash
set -euo pipefail

# rpm-ostree runs this inside the composed tree. bootc keeps root's home on /var.
sed -i -e 's, /root, /var/roothome,' -e '/^d- \/var\/roothome /d' /usr/lib/tmpfiles.d/provision.conf
rm -f /usr/lib/tmpfiles.d/home.conf
mkdir -p /usr/lib/systemd/system/local-fs.target.wants
ln -sf ../tmp.mount /usr/lib/systemd/system/local-fs.target.wants/tmp.mount
# Each unit starts as Fedora's presets set it, and setup.sh changes only the ones it names.
rm -rf /etc/systemd/system/*
systemctl preset-all
