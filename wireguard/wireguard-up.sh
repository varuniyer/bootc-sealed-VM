#!/usr/bin/env bash
set -euo pipefail

# This script creates wg0 at the VM's tunnel address, and wireguard-peers applies its key, port, and peers.
# ip runs from this script, because Fedora's policy lets init_t enter ifconfig_t only without
# NoNewPrivileges, and this script's domain runs ip in its own.
ip link add wg0 type wireguard
# Devices take addresses in 10.0.0.0/16 and each project's jobs one /16 of the rest, so wg0 routes
# the whole /8.
ip address add 10.0.0.1/8 dev wg0
ip link set wg0 up
