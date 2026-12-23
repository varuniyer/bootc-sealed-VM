#!/usr/bin/env bash
set -euo pipefail

# shellcheck source-path=SCRIPTDIR source=var-volume.sh
source /opt/scripts/var-volume.sh
volume_key_id=$(tpm2_nvread --hierarchy=o --size=64 "$volume_key_id_index")
# The NitroTPM holds the volume's only key, so headless=true makes an unlock it refuses fail at once.
# fixate-volume-key= refuses every volume but the one whose key's ID repart-var.sh recorded in the TPM.
exec systemd-cryptsetup attach var "$var_partition" - "tpm2-device=auto,headless=true,tpm2-signature=$pcr_directory/tpm2-pcr-signature.json,fixate-volume-key=$volume_key_id"
