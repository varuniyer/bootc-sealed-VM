#!/usr/bin/env bash
set -euo pipefail

/opt/scripts/ecr-login.sh
# bootc starts bootc-finalize-staged.service through systemctl before it stages an update. No systemd
# runs, so true stands in for systemctl, and this script finalizes the update itself.
mkdir -p /run/bootc-update
# bootc copies itself to $TMPDIR and executes the copy to enter install_t, and every other writable
# directory is noexec, so this script mounts one that only root enters.
mountpoint -q /run/bootc-update || mount -t tmpfs -o mode=0700,nosuid,nodev tmpfs /run/bootc-update
export TMPDIR=/run/bootc-update
ln -sfn /usr/bin/true /run/bootc-update/systemctl
PATH=/run/bootc-update:$PATH bootc upgrade
# bootc writes this file while a staged update waits, and a reboot empties /run.
[ -e /run/composefs/staged-deployment ] || exit 0
bootc composefs-finalize-staged
sync
# The init keeps services from signaling it, so the reboot goes to the kernel directly.
reboot -f
