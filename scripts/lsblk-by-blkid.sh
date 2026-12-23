#!/usr/bin/env bash
# bootc finds the ESP by the partition ID that lsblk reports. lsblk reads it from udev's database, which
# is empty without udevd, so this has lsblk read the disk through libblkid instead.
exec /usr/bin/lsblk --properties-by=blkid "$@"
