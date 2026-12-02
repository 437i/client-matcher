#!/bin/sh
set -eu

port=${FRONTEND_PORT-3000}
case "$port" in
    ''|*[!0-9]*) port= ;;
esac
while [ "${port#0}" != "$port" ]; do
    port=${port#0}
done
if [ -z "$port" ] || [ "${#port}" -gt 5 ] || [ "$port" -gt 65535 ]; then
    echo 'FRONTEND_PORT must be a decimal port from 1 to 65535' >&2
    exit 1
fi
