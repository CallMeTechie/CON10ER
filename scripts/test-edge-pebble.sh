#!/usr/bin/env bash
# Tests the certificates of CON10ER Edge (M30) against a local Pebble
# server: real HTTP-01 validation on the HTTP listener of Edge, serving on
# HTTPS with SNI and renewal. No real Let's Encrypt; high ports only.
#
# Starts ghcr.io/letsencrypt/pebble and pebble-challtestsrv (host network,
# random free ports), runs TestEdgeACMEWithPebble and removes both containers.
set -euo pipefail
cd "$(dirname "$0")/.."

free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'; }
DIR_PORT=$(free_port); MGMT_PORT=$(free_port); DNS_PORT=$(free_port); CHALL_MGMT=$(free_port); HTTP_PORT=$(free_port)
NAME="c10-edge-pebble-$$"
WORK=$(mktemp -d)
cleanup() { docker rm -f "$NAME" "$NAME-dns" >/dev/null 2>&1 || true; rm -rf "$WORK"; }
trap cleanup EXIT

cat > "$WORK/pebble.json" <<JSON
{"pebble": {"listenAddress": "127.0.0.1:$DIR_PORT", "managementListenAddress": "127.0.0.1:$MGMT_PORT",
  "certificate": "test/certs/localhost/cert.pem", "privateKey": "test/certs/localhost/key.pem",
  "httpPort": $HTTP_PORT, "tlsPort": $(free_port), "ocspResponderURL": "", "externalAccountBindingRequired": false}}
JSON

docker run -d --name "$NAME-dns" --network host ghcr.io/letsencrypt/pebble-challtestsrv:latest \
  -dnsserver "127.0.0.1:$DNS_PORT" -management "127.0.0.1:$CHALL_MGMT" -http01 "" -https01 "" -tlsalpn01 "" -doh "" \
  -defaultIPv4 127.0.0.1 -defaultIPv6 "" >/dev/null
docker run -d --name "$NAME" --network host -e PEBBLE_VA_NOSLEEP=1 -v "$WORK/pebble.json:/config.json:ro" \
  ghcr.io/letsencrypt/pebble:latest -config /config.json -dnsserver "127.0.0.1:$DNS_PORT" >/dev/null
docker cp "$NAME:/test/certs/pebble.minica.pem" "$WORK/minica.pem" >/dev/null
for _ in $(seq 1 30); do
  curl -sf --cacert "$WORK/minica.pem" "https://127.0.0.1:$DIR_PORT/dir" >/dev/null && break
  sleep 0.5
done

CON10ER_TEST_PEBBLE_DIRECTORY="https://127.0.0.1:$DIR_PORT/dir" \
CON10ER_TEST_PEBBLE_CA="$WORK/minica.pem" \
CON10ER_TEST_PEBBLE_ROOTS="https://127.0.0.1:$MGMT_PORT/roots/0" \
CON10ER_TEST_PEBBLE_HTTP_PORT="$HTTP_PORT" \
  go test -count=1 -run TestEdgeACMEWithPebble -v ./internal/edge/ "$@" || { docker logs "$NAME" 2>&1 | tail -20; exit 1; }
