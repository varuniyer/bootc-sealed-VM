#!/usr/bin/env bash
set -euo pipefail

script_utils=/opt/scripts/script-utils
# An empty key lists the VM's Parameter Store keys.
keys=$($script_utils fetch-parameter '')
# The vm-resources commands remove pending-secrets from Parameter Store once a boot has stored it, so
# each boot stores the pending secrets and reads them from the secret store. A key that
# pending-secrets lacks keeps its stored value, and the sync keeps the stored values after a reboot.
if grep -qx pending-secrets <<< "$keys"; then
    $script_utils fetch-parameter pending-secrets | $script_utils store-pending-secrets "$STATE_DIRECTORY"
    sync -f "$STATE_DIRECTORY"
fi

# fetch_matching_parameter prints the Parameter Store value of $1 and stops the boot unless the value
# matches the whole pattern that the pattern name $2 names. systemd, Caddy, openssl, and mail senders parse the files these
# values reach.
fetch_matching_parameter() {
    $script_utils fetch-parameter "$1" | $script_utils matching-value "$2" "$1"
}

# caddy.service loads this file with EnvironmentFile=, and Caddy fills the Caddyfile's {$VAR}
# placeholders from that environment. Caddy separates site addresses with spaces.
domain=$(fetch_matching_parameter domain hostname)
acme_email=$(fetch_matching_parameter acme-email email-address)
website_alias_domains=$(fetch_matching_parameter website-alias-domains hostname-list)
# An empty list of mail alias domains is stored as ",". Caddy serves the MTA-STS policy under
# mta-sts.<alias> for each mail alias domain.
mail_alias_domains=$(fetch_matching_parameter mail-alias-domains mail-alias-domains)
mta_sts_alias_names=
if [ "$mail_alias_domains" != , ]; then mta_sts_alias_names=mta-sts.${mail_alias_domains//, / mta-sts.}; fi
printf 'DOMAIN=%s\nACME_EMAIL=%s\nWEBSITE_ALIAS_DOMAINS=%s\nMTA_STS_ALIAS_NAMES=%s\n' "$domain" "$acme_email" "${website_alias_domains//,/ }" "$mta_sts_alias_names" > /run/caddy/environment

mkdir -p /run/caddy/mta-sts/.well-known
mta_sts_policy=$(fetch_matching_parameter mta-sts-policy mta-sts-policy)
printf '%s\n' "$mta_sts_policy" > /run/caddy/mta-sts/.well-known/mta-sts.txt

# stalwart-apply.sh applies the plan rendered here, and Stalwart reads its DKIM and Web Push keys,
# its relay password, and its deSEC token from the files the plan names.
mail_user=$($script_utils fetch-parameter mail-user)
dkim_selector=$($script_utils fetch-parameter dkim-selector)
tunnel_name=$(fetch_matching_parameter tunnel-name hostname)
relay_host=$(fetch_matching_parameter relay-host hostname)
relay_username=$(fetch_matching_parameter relay-username access-key-id)
$script_utils stalwart-plan "$domain" "$mail_alias_domains" "$acme_email" "$dkim_selector" "$mail_user" "$tunnel_name" "$relay_host" "$relay_username" < "$STATE_DIRECTORY/mail-password-hash" > /run/stalwart/plan.ndjson
cp "$STATE_DIRECTORY/dkim-key" "$STATE_DIRECTORY/web-push-key" "$STATE_DIRECTORY/relay-password" "$STATE_DIRECTORY/desec-token" /run/stalwart/
# wireguard-sync gives wg0 the VM's key, whose public half vm-resources provision recorded.
cp "$STATE_DIRECTORY/wireguard-key" /run/wireguard/private-key
# device-preshared-keys gathers the stored keys into a JSON object of device name to key, which wireguard-sync
# reads. vm-resources remove-device removes a device from wireguard-devices alone, so device-preshared-keys
# also drops an unlisted device's key from the secret store.
$script_utils fetch-parameter wireguard-devices | $script_utils device-preshared-keys "$STATE_DIRECTORY" > /run/wireguard/device-preshared-keys
# PostgreSQL clients reach it over WireGuard under the tunnel name and trust only the tunnel CA,
# which vm-resources provision makes. Each boot issues PostgreSQL a certificate for a key made for that boot,
# so the CA key stays in the secret store.
tunnel_ca_certificate=$($script_utils fetch-parameter tunnel-ca-certificate)
# PostgreSQL reads the key through its group, which the directory's setgid bit gives the files, and
# openssl writes a key with mode 0600. The certificate lasts under Apple's 825-day limit.
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out /run/postgresql-tls/tunnel-key
chmod 0640 /run/postgresql-tls/tunnel-key
openssl x509 -new -force_pubkey /run/postgresql-tls/tunnel-key -subj "/CN=$tunnel_name" -CA <(printf '%s' "$tunnel_ca_certificate") -CAkey "$STATE_DIRECTORY/tunnel-ca-key" -days 397 \
    -extfile <(printf 'subjectAltName=DNS:%s\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\n' "$tunnel_name") -out /run/postgresql-tls/tunnel-certificate
printf 'STALWART_PUBLIC_URL=https://%s\n' "$tunnel_name" > /run/stalwart/environment
