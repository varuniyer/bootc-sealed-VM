#!/usr/bin/env bash
set -euo pipefail

tailscale() { /usr/bin/tailscale --socket=/run/tailscale/tailscaled.sock "$@"; }
# A boot joins the tailnet with the stored auth key, which reaches tailscale as a file's name.
auth_key=/run/boot-configuration/tailscale-auth-key
# The key is for one use, so a node that holds a login joins without it.
join_tailnet() {
    local status options=(--accept-dns=false --netfilter-mode=off --hostname=bootc-vm --timeout=30s)
    status=$(tailscale status --json --peers=false) || return
    if [ -s "$auth_key" ] && grep -q '"BackendState": *"NeedsLogin"' <<< "$status"; then
        options+=("--auth-key=file:$auth_key")
    fi
    tailscale up "${options[@]}"
}
until join_tailnet; do sleep 5; done
# Each server answers under the MagicDNS name of its own Tailscale Service, where tailscaled ends
# TLS for david and solomail, which take plain connections on Unix sockets.
backends=unix:/run/tailnet-backends
tailscale serve --service=svc:david --https=443 "$backends/david"
tailscale serve --service=svc:solomail --tls-terminated-tcp=465 "$backends/submission"
tailscale serve --service=svc:solomail --tls-terminated-tcp=993 "$backends/imap"
tailscale serve --service=svc:gologdb --tcp=7001 "$backends/gologdb"
# gologdb ends its own TLS under a certificate that the node gets once the tailnet approves it as the
# Service's host. gologdb reads both files at its start and restarts until they exist.
status=$(tailscale status --json --peers=false)
suffix=$(grep -m1 -oP '"MagicDNSSuffix": *"\K[^"]+' <<< "$status")
until tailscale cert --cert-file=/run/gologdb/certificate.pem --key-file=/run/gologdb/key.pem "gologdb.$suffix"; do sleep 60; done
chown 2004:2004 /run/gologdb/key.pem
