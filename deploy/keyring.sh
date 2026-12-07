#!/bin/sh
set -eu
umask 077

export HOME=/keyring
export XDG_RUNTIME_DIR=/tmp/hhub-keyring
export DBUS_SESSION_BUS_ADDRESS=unix:path=/run/hhub-keyring/bus.sock
mkdir -p "$XDG_RUNTIME_DIR" "$HOME"
chmod 0700 /run/hhub-keyring
test -s /run/keyring-unlock
rm -f /run/hhub-keyring/bus.sock
dbus-daemon --config-file=/etc/hhub/keyring-bus.conf --nofork --nopidfile &
bus=$!
trap 'kill "$bus" 2>/dev/null || true' EXIT
trap 'exit 0' INT TERM

tries=0
until test -S /run/hhub-keyring/bus.sock; do
    kill -0 "$bus"
    tries=$((tries + 1))
    test "$tries" -lt 50
    sleep 0.1
done
gnome-keyring-daemon --components=secrets --foreground --unlock </run/keyring-unlock >/dev/null &
keyring=$!
trap 'kill "$keyring" "$bus" 2>/dev/null || true' EXIT
tries=0
until dbus-send --session --print-reply --reply-timeout=1000 --dest=org.freedesktop.secrets \
    /org/freedesktop/secrets/collection/login org.freedesktop.DBus.Properties.Get \
    string:org.freedesktop.Secret.Collection string:Locked 2>/dev/null | grep -q 'boolean false'; do
    kill -0 "$keyring"
    tries=$((tries + 1))
    test "$tries" -lt 50
    sleep 0.1
done
wait "$keyring"
