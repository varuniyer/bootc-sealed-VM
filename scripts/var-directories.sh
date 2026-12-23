#!/usr/bin/env bash
set -euo pipefail

# This script makes what programs expect under /var, which the first boot finds empty, and the services' directories.
install -d /var/lib /var/log /run/lock /run/caddy
install -d -m 1777 /var/tmp
install -d -m 0700 /var/roothome /var/lib/boot-configuration /run/boot-configuration
# tailscaled, user 2005, owns its state and its socket's directory, which the root scripts that reach the
# socket can enter. Its group alone enters the directory of the sockets that confined makes for the servers.
install -d -m 0755 -o 2005 -g 2005 /run/tailscale
install -d -m 0700 -o 2005 -g 2005 /var/lib/tailscale
chown -R 2005:2005 /var/lib/tailscale
install -d -m 0710 -g 2005 /run/tailnet-backends
ln -sfn ../run /var/run
ln -sfn ../run/lock /var/lock
# Every boot re-owns and relabels, so an image update that changes the SELinux policy leaves each file readable.
install -d -m 0700 /var/lib/caddy
chown -R caddy:caddy /var/lib/caddy
restorecon -R /var
