#!/usr/bin/env bash
set -euo pipefail
source /check/start-recovery-mode.sh

# The stalwart-check stage runs this with the verified Stalwart release, which drops a setting it does not know
# without an error. The stage fails unless the server stores every value the plan sets outside its ACME settings
# and the SpamFilterMaintenance task, in a new store and in one that the previous image's Stalwart made.
mkdir -p /run/stalwart /var/lib/stalwart
cd /run/stalwart
openssl genpkey -quiet -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out dkim-key
openssl genpkey -quiet -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out web-push-key
printf 'relay-password' > relay-password
printf 'desec-token' > desec-token

# render_plan renders the plan with the script-utils binary at $1, without the AcmeProvider, whose creation registers
# a Let's Encrypt account. The hash is the one that vm-resource-commands/change_passwords.go's bcrypt call made of
# check-password.
render_plan() {
    # shellcheck disable=SC2016
    printf '%s' '$2a$12$/PvNqAg4.UpUacGcHBdDr.AKG6WZib8hNpFRzc9KhkN.pm1XaeDdO' | "$1" stalwart-plan --without-acme example.org example.net postmaster@example.org check mailbox vm.example.org email-smtp.us-east-2.amazonaws.com AKIAIOSFODNN7EXAMPLE
}
# apply_plan starts the server $1 in recovery mode and applies the rendered plan $3 with the CLI $2.
apply_plan() {
    start_recovery_mode "$1"
    run_with_admin_login "$2" apply --quiet --file "$3" >/dev/null
}
# fetch_login_status prints the status with which the session endpoint answers a login as the mailbox with the password $1.
# The login names the domain, because the running server read its default domain before the apply set one.
fetch_login_status() { curl -q -so /dev/null -w '%{http_code}' --user "mailbox@example.org:$1" "$STALWART_URL/jmap/session"; }
# check_stored fails unless the running server stores every value plan.ndjson sets but the SpamFilterMaintenance task's,
# stores no other item of a reconciled type, and verifies the mailbox's password. The snapshot covers the
# planned types and drops the references to the types --allow-unresolved names. $1 names the store.
check_stored() {
    local planned_object_lines failures accepted_status refused_status
    local -a planned_objects=()
    planned_object_lines=$(script-utils planned-objects < plan.ndjson | sort -u)
    if [ -n "$planned_object_lines" ]; then mapfile -t planned_objects <<< "$planned_object_lines"; fi
    run_with_admin_login stalwart-cli snapshot --quiet --include-secrets --allow-unresolved AcmeProvider,Certificate,Directory,PublicKey,Role,SymmetricKey,Tenant --output snapshot.ndjson "${planned_objects[@]}"
    failures=$(script-utils plan-differences plan.ndjson snapshot.ndjson)
    [ -z "$failures" ] || { printf 'In %s, the store of this Stalwart release differs from the plan:\n%s\n' "$1" "$failures" >&2; exit 1; }
    # The snapshot masks the password hash, so a login shows whether Stalwart verifies the planned one. Only
    # recovery mode has opened the store, which therefore holds no role, so the session endpoint answers a
    # verified password with 403 and any other with 401.
    accepted_status=$(fetch_login_status check-password)
    refused_status=$(fetch_login_status another-password)
    [ "$accepted_status $refused_status" = '403 401' ] || { printf 'In %s, this Stalwart release answered %s to the mailbox password and %s to another password.\n' "$1" "$accepted_status" "$refused_status" >&2; exit 1; }
}

render_plan script-utils > plan.ndjson
apply_plan /usr/bin/stalwart stalwart-cli plan.ndjson
check_stored 'a new store'
stop_server
# build-and-publish.sh copies the server, CLI, and script-utils binary of the previous image to /previous, and
# leaves it empty before the first image.
previous_files=$(ls -A /previous)
if [ -n "$previous_files" ]; then
    rm -r /var/lib/stalwart
    mkdir /var/lib/stalwart
    render_plan /previous/script-utils > previous-plan.ndjson
    apply_plan /previous/stalwart /previous/stalwart-cli previous-plan.ndjson
    stop_server
    apply_plan /usr/bin/stalwart stalwart-cli plan.ndjson
    check_stored "the previous image's store"
fi
