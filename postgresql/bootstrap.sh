#!/usr/bin/env bash
set -euo pipefail

# $PGDATA appears only at the final rename, so boot-postgresql.sh's first-boot test stays true after a failed attempt.
staging_directory=$PGDATA.staging
rm -rf "$staging_directory"
# The script's standard input holds the experiments password's hash, which psql alone reads. initdb and
# pg_ctl take /dev/null, so the server that pg_ctl starts holds no end of the hash's pipe.
initdb -D "$staging_directory" < /dev/null
# The bootstrap's server listens on its socket alone, so it starts before wg0 exists.
pg_ctl -D "$staging_directory" -o "-c config_file=/etc/postgresql/postgresql.conf -c listen_addresses=''" -w start < /dev/null
psql -d postgres -v ON_ERROR_STOP=1 -qX -f /usr/share/boot-postgresql/bootstrap.sql
pg_ctl -D "$staging_directory" -w stop < /dev/null
mv -T "$staging_directory" "$PGDATA"
