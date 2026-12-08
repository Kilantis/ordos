#!/bin/sh
# Starts Gitea, then creates its administrator account when it is missing.
# The account name is GITEA_ADMIN; its password is in /run/factory/password.
set -eu
/usr/local/bin/docker-entrypoint.sh &
gitea_pid=$!
trap 'kill -TERM "$gitea_pid"; wait "$gitea_pid"' TERM INT

until wget -q -O /dev/null http://127.0.0.1:3000/api/healthz 2>/dev/null; do
    kill -0 "$gitea_pid" 2>/dev/null || exit 1
    sleep 1
done
if ! gitea -c "$GITEA_APP_INI" admin user list --admin | awk 'NR > 1 {print $2}' | grep -qx "$GITEA_ADMIN"; then
    gitea -c "$GITEA_APP_INI" admin user create --admin --username "$GITEA_ADMIN" \
        --password "$(cat /run/factory/password)" --email "$GITEA_ADMIN@rooms.localhost" \
        --must-change-password=false >/dev/null
    echo "Created the Gitea administrator $GITEA_ADMIN"
fi
wait "$gitea_pid"
