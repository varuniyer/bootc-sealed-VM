#!/usr/bin/env bash
set -euo pipefail

# This script makes what programs expect under /var, which the first boot finds empty, and the services' directories.
install -d /var/lib /var/log /run/lock /run/caddy
install -d -m 1777 /var/tmp
install -d -m 0700 /var/roothome /var/lib/boot-configuration /run/boot-configuration /var/lib/tailscale /run/tailscale
ln -sfn ../run /var/run
ln -sfn ../run/lock /var/lock
# Every boot re-owns and relabels, so an image update that changes the SELinux policy leaves each file readable.
install -d -m 0700 /var/lib/caddy
chown -R caddy:caddy /var/lib/caddy
restorecon -R /var
