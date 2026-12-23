# shellcheck shell=bash disable=SC2034
# The root mount is composefs, backed by no block device, so the disk that holds the root partition
# comes from /sysroot, which is that partition's own mount.
root_partition=$(findmnt -fno SOURCE /sysroot)
disk=$(lsblk -no PKNAME "$root_partition")
# sfdisk reads the partition table from the disk itself, so the answer never waits for udev, and its
# dump writes each quote, backslash, and byte outside printable ASCII in a name as \xHH, so only the
# name var appears as name="var". The partition is missing until systemd-repart creates it.
partitions=$(sfdisk --dump "/dev/$disk")
var_partition=
while read -r line; do
    if [[ $line =~ ^([^ ]+)\ :\ .*,\ name=\"var\"(,|$) ]]; then
        [ -z "$var_partition" ] || { echo "/dev/$disk holds more than one partition named var." >&2; exit 1; }
        var_partition=${BASH_REMATCH[1]}
    fi
done <<< "$partitions"
# volume_key_id_index is the TPM NV index that holds the ID of /var's volume key, spelled as tpm2_getcap prints it. Only code
# that runs in the VM can write the TPM, so a writer of the disk cannot change the ID.
volume_key_id_index=0x1800000
# systemd-stub passes the PCR key's public half and the PCR 11 signature to the initramfs, which copies them to
# /run/systemd. systemd renames that directory as it hands over to an init other than itself.
pcr_directory=/run/systemd.pre-switch-root
