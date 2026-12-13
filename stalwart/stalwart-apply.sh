#!/usr/bin/env bash
set -euo pipefail
source /opt/scripts/start-recovery-mode.sh

# Stalwart handles no mail until the plan is applied, and the server stalwart.service starts holds no
# admin account or secret.
start_recovery_mode /usr/bin/stalwart

# Creating the ACME provider registers its account with Let's Encrypt, so an unreachable CA fails
# the first boot's apply until it answers.
until run_with_admin_login /usr/bin/stalwart-cli apply --file /run/stalwart/plan.ndjson; do sleep 30; done
