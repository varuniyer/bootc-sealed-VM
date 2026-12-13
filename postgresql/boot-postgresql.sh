#!/usr/bin/env bash
set -euo pipefail

# Each boot bootstraps until one bootstrap succeeds. vm-resources removes the experiments password's
# hash from Parameter Store only once PostgreSQL accepts connections.
if [ ! -d "$PGDATA" ]; then
    /opt/scripts/script-utils fetch-parameter postgresql-experiments-password-hash |
        setpriv --reuid=postgres --regid=postgres --init-groups --no-new-privs /opt/scripts/bootstrap.sh
fi
