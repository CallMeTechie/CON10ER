#!/usr/bin/env bash
# Tests the certificates of CON10ER Edge (M30, M36) against local Pebble
# servers: real HTTP-01 validation on the HTTP listener of Edge, serving on
# HTTPS with SNI and renewal; wildcard certificates with real DNS-01
# validations for all ways (own DNS server, RFC 2136 with TSIG, CNAME
# delegation, API of a provider). No real Let's Encrypt; high ports only.
#
# Starts ghcr.io/letsencrypt/pebble twice (HTTP-01 against
# pebble-challtestsrv; DNS-01 against a resolver the test itself runs) and
# pebble-challtestsrv (host network, random free ports), runs
# TestEdgeACMEWithPebble and TestEdgeWildcardDNS01WithPebble and removes the
# containers.
set -euo pipefail
cd "$(dirname "$0")/.."

free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'; }
DIR_PORT=$(free_port); MGMT_PORT=$(free_port); DNS_PORT=$(free_port); CHALL_MGMT=$(free_port); HTTP_PORT=$(free_port)
DNS01_DIR_PORT=$(free_port); DNS01_MGMT_PORT=$(free_port); RESOLVER_PORT=$(free_port)
NAME="c10-edge-pebble-$$"
WORK=$(mktemp -d)
cleanup() { docker rm -f "$NAME" "$NAME-dns" "$NAME-dns01" >/dev/null 2>&1 || true; rm -rf "$WORK"; }
trap cleanup EXIT

cat > "$WORK/pebble.json" <<JSON
{"pebble": {"listenAddress": "127.0.0.1:$DIR_PORT", "managementListenAddress": "127.0.0.1:$MGMT_PORT",
  "certificate": "test/certs/localhost/cert.pem", "privateKey": "test/certs/localhost/key.pem",
  "httpPort": $HTTP_PORT, "tlsPort": $(free_port), "ocspResponderURL": "", "externalAccountBindingRequired": false}}
JSON

cat > "$WORK/pebble-dns01.json" <<JSON
{"pebble": {"listenAddress": "127.0.0.1:$DNS01_DIR_PORT", "managementListenAddress": "127.0.0.1:$DNS01_MGMT_PORT",
  "certificate": "test/certs/localhost/cert.pem", "privateKey": "test/certs/localhost/key.pem",
  "httpPort": $(free_port), "tlsPort": $(free_port), "ocspResponderURL": "", "externalAccountBindingRequired": false}}
JSON

docker run -d --name "$NAME-dns" --network host ghcr.io/letsencrypt/pebble-challtestsrv:latest \
  -dnsserver "127.0.0.1:$DNS_PORT" -management "127.0.0.1:$CHALL_MGMT" -http01 "" -https01 "" -tlsalpn01 "" -doh "" \
  -defaultIPv4 127.0.0.1 -defaultIPv6 "" >/dev/null
docker run -d --name "$NAME" --network host -e PEBBLE_VA_NOSLEEP=1 -v "$WORK/pebble.json:/config.json:ro" \
  ghcr.io/letsencrypt/pebble:latest -config /config.json -dnsserver "127.0.0.1:$DNS_PORT" >/dev/null
docker run -d --name "$NAME-dns01" --network host -e PEBBLE_VA_NOSLEEP=1 -v "$WORK/pebble-dns01.json:/config.json:ro" \
  ghcr.io/letsencrypt/pebble:latest -config /config.json -dnsserver "127.0.0.1:$RESOLVER_PORT" >/dev/null
docker cp "$NAME:/test/certs/pebble.minica.pem" "$WORK/minica.pem" >/dev/null
for port in "$DIR_PORT" "$DNS01_DIR_PORT"; do
  for _ in $(seq 1 30); do
    curl -sf --cacert "$WORK/minica.pem" "https://127.0.0.1:$port/dir" >/dev/null && break
    sleep 0.5
  done
done

CON10ER_TEST_PEBBLE_DIRECTORY="https://127.0.0.1:$DIR_PORT/dir" \
CON10ER_TEST_PEBBLE_CA="$WORK/minica.pem" \
CON10ER_TEST_PEBBLE_ROOTS="https://127.0.0.1:$MGMT_PORT/roots/0" \
CON10ER_TEST_PEBBLE_HTTP_PORT="$HTTP_PORT" \
CON10ER_TEST_PEBBLE_DNS01_DIRECTORY="https://127.0.0.1:$DNS01_DIR_PORT/dir" \
CON10ER_TEST_PEBBLE_DNS01_RESOLVER="127.0.0.1:$RESOLVER_PORT" \
  go test -count=1 -run 'TestEdgeACMEWithPebble|TestEdgeWildcardDNS01WithPebble' -v ./internal/edge/ "$@" ||
  { docker logs "$NAME" 2>&1 | tail -20; docker logs "$NAME-dns01" 2>&1 | tail -30; exit 1; }
