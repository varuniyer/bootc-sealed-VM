#!/usr/bin/env bash
set -euo pipefail

# shellcheck source-path=SCRIPTDIR source=var-volume.sh
source /opt/scripts/var-volume.sh
# The first boot defines the index after it creates /var, so every later boot stops here.
nv_indices=$(tpm2_getcap handles-nv-index)
if grep -qx -- "- $volume_key_id_index" <<< "$nv_indices"; then
    exit 0
fi
# Only the volume this boot creates has a key that no writer of the disk chose.
if [ -n "$var_partition" ]; then
    echo "$var_partition exists and the TPM holds no volume key ID, so this boot creates no /var." >&2
    exit 1
fi
# PCR 7 records the Secure Boot state and certificate, and PCR 12 every option, credential, and addon a boot
# passes to the UKI from outside it, so /var stays locked under a change to either. The PCR 11 policy admits any
# UKI whose PCR 11 values the PCR key signed. systemd-stub passes that key's public half to the initramfs, which copies it to /run.
systemd-repart --dry-run=no --tpm2-device=auto --tpm2-pcrs=7+12 --tpm2-public-key=/run/systemd/tpm2-pcr-public-key.pem --tpm2-public-key-pcrs=11 --generate-crypttab=/run/repart-var.crypttab "/dev/$disk"
# systemd-repart adds fixate-volume-key= to the crypttab only for a volume it formatted in this run.
volume_key_id=$(grep -oP '^var .*fixate-volume-key=\K[0-9a-f]{64}$' /run/repart-var.crypttab)
tpm2_nvdefine --hierarchy=o --size=64 --attributes='ownerread|ownerwrite' "$volume_key_id_index"
printf %s "$volume_key_id" | tpm2_nvwrite --hierarchy=o --input=- "$volume_key_id_index"
