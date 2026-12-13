server_pid=
stop_server() { [ -z "$server_pid" ] || { kill "$server_pid"; wait "$server_pid" || true; server_pid=; }; }
trap stop_server EXIT
# start_recovery_mode starts the Stalwart server $1 in recovery mode, which serves only the management API at STALWART_URL.
# It exits the script if the server stops before it answers. The recovery admin exists for this run alone, and
# its login stays in unexported STALWART_URL, STALWART_USER, and STALWART_PASSWORD for run_with_admin_login.
start_recovery_mode() {
    STALWART_URL=http://127.0.0.1:8008 STALWART_USER=admin
    STALWART_PASSWORD=$(head -c 32 /dev/urandom | base64)
    local listener=${STALWART_URL#http://}
    # On a store without an Application, Stalwart adds the enabled WebUI and creates its unpack directory under
    # TMPDIR before it fetches the bundle. No directory can be created inside /dev/null, so it fetches nothing.
    TMPDIR=/dev/null STALWART_RECOVERY_MODE=1 STALWART_RECOVERY_MODE_BIND=${listener%:*} STALWART_RECOVERY_MODE_PORT=${listener##*:} STALWART_RECOVERY_ADMIN="$STALWART_USER:$STALWART_PASSWORD" \
        "$1" --config /etc/stalwart/config.json &
    server_pid=$!
    until curl -q -so /dev/null "$STALWART_URL/"; do kill -0 "$server_pid" 2>/dev/null || { server_pid=; exit 1; }; sleep 1; done
}
run_with_admin_login() { STALWART_URL=$STALWART_URL STALWART_USER=$STALWART_USER STALWART_PASSWORD=$STALWART_PASSWORD "$@"; }
