#!/usr/bin/env bash
set -euo pipefail

# Calls the action $2 of the AWS service whose endpoint prefix is $1 with the JSON request $3, as the
# VM's instance role, and prints the response. The role's credentials reach curl through its
# configuration on stdin, so none appears in argv.
source /opt/scripts/imds.sh
region=$(fetch_metadata placement/region)
role_name=$(fetch_metadata iam/security-credentials/)
fetch_metadata "iam/security-credentials/$role_name" | /opt/scripts/script-utils aws-credentials | \
    curl -q -sS --fail-with-body -K - --aws-sigv4 "aws:amz:$region:${1##*.}" -H "X-Amz-Target: $2" -H 'Content-Type: application/x-amz-json-1.1' --data "$3" "https://$1.$region.amazonaws.com/"
