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
# david and solomail take plain connections on loopback, and tailscaled ends TLS for them under the
# VM's MagicDNS name.
tailscale serve --bg --https=8443 http://127.0.0.1:5232
tailscale serve --bg --tls-terminated-tcp=465 tcp://127.0.0.1:4650
tailscale serve --bg --tls-terminated-tcp=993 tcp://127.0.0.1:9930
# gologdb's clients reach it under the same name, whose certificate comes from Let's Encrypt through
# Tailscale. gologdb reads both files at its start and restarts until they exist.
status=$(tailscale status --json --peers=false)
name=$(grep -oP '"DNSName": *"\K[^"]+(?=\.")' <<< "$status")
until tailscale cert --cert-file=/run/gologdb/certificate.pem --key-file=/run/gologdb/key.pem "$name"; do sleep 300; done
chown 2004:2004 /run/gologdb/key.pem
