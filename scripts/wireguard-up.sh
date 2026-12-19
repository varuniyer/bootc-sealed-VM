#!/usr/bin/env bash
set -euo pipefail

# This script creates wg0 at the VM's tunnel address, and wireguard-sync applies its key, port, and peers.
# Under NoNewPrivileges, Fedora's policy lets init_t enter unconfined_service_t for this script
# but not ifconfig_t for ip. The script runs ip within unconfined_service_t.
ip link add wg0 type wireguard
# Devices take addresses in 10.0.0.0/16 and each project's jobs one /16 of the rest, so wg0 routes
# the whole /8.
ip address add 10.0.0.1/8 dev wg0
ip link set wg0 up
