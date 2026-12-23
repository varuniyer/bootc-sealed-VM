# shellcheck shell=bash disable=SC2034
found_var=$(/opt/scripts/vm-setup find-var)
read -r disk volume_key_id_index pcr_directory var_partition <<< "$found_var"
