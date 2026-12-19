#!/usr/bin/env bash
set -euo pipefail

# ECR's registry password lasts twelve hours, so before each update fetch this script obtains a new
# one as the VM's instance role. bootc reads it from /etc/ostree/auth.json.
( umask 077; /opt/scripts/aws-api.sh api.ecr AmazonEC2ContainerRegistry_V20150921.GetAuthorizationToken '{}' | /opt/scripts/script-utils ecr-auth > /etc/ostree/auth.json )
