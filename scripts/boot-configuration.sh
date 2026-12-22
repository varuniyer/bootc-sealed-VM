#!/usr/bin/env bash
set -euo pipefail

script_utils=/opt/scripts/script-utils
# An empty key lists the VM's Parameter Store keys.
keys=$($script_utils fetch-parameter '')
# The vm-resources commands remove pending-secrets from Parameter Store once a boot has stored it, so
# each boot stores the pending secrets and reads them from the secret store. A key that
# pending-secrets lacks keeps its stored value.
if grep -qx pending-secrets <<< "$keys"; then
    $script_utils fetch-parameter pending-secrets | $script_utils store-pending-secrets "$STATE_DIRECTORY"
    sync -f "$STATE_DIRECTORY"
fi
# The command that rebooted the VM waits on the console for its token, and then removes the pending
# secrets from Parameter Store.
if [ -e "$STATE_DIRECTORY/boot-request" ]; then
    echo "stored boot request $(<"$STATE_DIRECTORY/boot-request")"
fi

# fetch_matching_parameter prints the Parameter Store value of $1 and stops the boot unless the value
# matches the whole pattern that the pattern name $2 names. Caddy and mail senders parse the files
# these values reach.
fetch_matching_parameter() {
    $script_utils fetch-parameter "$1" | $script_utils matching-value "$2" "$1"
}
# fetch_word prints the Parameter Store value of $1 and stops the boot unless it is one run of
# printable characters, so it stays one line of an arguments file.
fetch_word() {
    local value
    value=$($script_utils fetch-parameter "$1")
    [[ $value =~ ^[[:graph:]]+$ ]] || { echo "The parameter $1 is not one word." >&2; return 1; }
    printf '%s\n' "$value"
}
# give_secret copies the secret $1 of the secret store to the file $3, which only the user $2 reads.
give_secret() {
    install -m 0400 -o "$2" -g "$2" "$STATE_DIRECTORY/$1" "$3"
}

domain=$(fetch_matching_parameter domain hostname)
acme_email=$(fetch_matching_parameter acme-email email-address)
website_alias_domains=$(fetch_matching_parameter website-alias-domains hostname-list)
# An empty list of mail alias domains is stored as ",". Caddy serves the MTA-STS policy under
# mta-sts.<alias> for each mail alias domain.
mail_alias_domains=$(fetch_matching_parameter mail-alias-domains mail-alias-domains)
mta_sts_alias_names=
recipients=$domain
if [ "$mail_alias_domains" != , ]; then
    mta_sts_alias_names=mta-sts.${mail_alias_domains//, / mta-sts.}
    recipients+=", $mail_alias_domains"
fi
# Caddy reads this file with --envfile and fills the Caddyfile's {$VAR} placeholders from it.
printf 'DOMAIN=%s\nACME_EMAIL=%s\nWEBSITE_ALIAS_DOMAINS=%s\nMTA_STS_ALIAS_NAMES=%s\n' "$domain" "$acme_email" "${website_alias_domains//,/ }" "$mta_sts_alias_names" > /run/caddy/environment

# confined appends each line of a service's arguments file to its command as one argument.
mail_user=$(fetch_word mail-user)
dkim_selector=$(fetch_word dkim-selector)
relay_host=$(fetch_matching_parameter relay-host hostname)
relay_username=$(fetch_matching_parameter relay-username access-key-id)
printf '%s\n' -user "$mail_user" > "$RUNTIME_DIRECTORY/david-arguments"
printf '%s\n' -hostname "mail.$domain" -recipients "$recipients" -user "$mail_user" -relay "$relay_host:465" \
    -relay-user "$relay_username" -dkim-domain "$domain" -dkim-selector "$dkim_selector" > "$RUNTIME_DIRECTORY/solomail-arguments"
mta_sts_mode=$(fetch_word mta-sts-mode)
mta_sts_max_age=$(fetch_word mta-sts-max-age)
printf '%s\n' -mta-sts-mode "$mta_sts_mode" -mta-sts-max-age "$mta_sts_max_age" >> "$RUNTIME_DIRECTORY/solomail-arguments"
# gologdb admits its administrative login from loopback, or from the networks of this parameter in
# its place.
: > "$RUNTIME_DIRECTORY/gologdb-arguments"
if grep -qx gologdb-admin-networks <<< "$keys"; then
    admin_networks=$(fetch_word gologdb-admin-networks)
    printf '%s\n' -admin-networks "$admin_networks" > "$RUNTIME_DIRECTORY/gologdb-arguments"
fi

mkdir -p /run/david /run/solomail /run/gologdb
# The user IDs are those of the services in /etc/confined.json.
give_secret david-password-hash 2003 /run/david/password-hash
give_secret mail-password-hash 2002 /run/solomail/password-hash
give_secret relay-password 2002 /run/solomail/relay-password
give_secret dkim-key 2002 /run/solomail/dkim-key.pem
give_secret desec-token 2002 /run/solomail/desec-token
give_secret gologdb-admin-password-hash 2004 /run/gologdb/admin-password-hash
# tailscale-up.sh needs the key only until the VM has joined, so a boot without one goes on.
if [ -e "$STATE_DIRECTORY/tailscale-auth-key" ]; then
    give_secret tailscale-auth-key 0 "$RUNTIME_DIRECTORY/tailscale-auth-key"
fi
