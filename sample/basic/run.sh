#!/bin/sh
set -eu

cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
pids=""
cleanup() {
    for pid in $pids; do kill "$pid" 2>/dev/null || true; done
    for pid in $pids; do wait "$pid" 2>/dev/null || true; done
    rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Build binaries so cleanup can stop each server directly.
go build -o "$tmp/upstream" ./sample/basic/server.go
go build -o "$tmp/rtr" ./cmd/server

"$tmp/upstream" -port 18080 -name first &
pids="$pids $!"
"$tmp/upstream" -port 18081 -name second &
pids="$pids $!"
"$tmp/rtr" serve -m sample/basic/rtr.kdl &
pids="$pids $!"

# Retry while the listeners come up.
curl -fsS --noproxy '*' --retry 5 --retry-connrefused --max-time 5 'http://localhost:8050/hello?name=rtr'
curl -fsS --noproxy '*' --retry 5 --retry-connrefused --max-time 5 'http://localhost:8051/hello?name=rtr'
