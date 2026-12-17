#!/usr/bin/env bash
# End-to-end test for scripts/install.sh against a local fake release.
#
#   scripts/test-install.sh
#
# What it does (everything in a temporary directory, on high ports, removed afterwards):
#   - local registry (mirror.gcr.io/library/registry:2) with two real server images as 0.2.0 and 0.3.0
#   - HTTPS file server with a self-signed certificate (CURL_CA_BUNDLE) that plays GitHub:
#     api/latest.json (releases/latest) and download/<tag>/{compose.yaml,SHA256SUMS}
#   - install 0.2.0, check health, .env (mode 600, secret not printed) and data directory
#   - create the first administrator, second run (idempotent: nothing changes)
#   - update to 0.3.0 (--update --yes): data stays, setup is still done
#   - run after an update from the interface (.env still names the old version): .env follows
#   - wrong checksum (abort, nothing changes), downgrade (refused), fresh install with wrong checksum
#
# Needs: docker with compose v2, curl, openssl, python3, setsid (no terminal for install.sh), root (data directory belongs to 65532).
# Images: CON10ER_TEST_IMAGE_OLD (default ghcr.io/callmetechie/con10er:0.2.0) and
#         CON10ER_TEST_IMAGE_NEW (default ghcr.io/callmetechie/con10er:0.3.0); their own version
#         (con10er-server -version) must be 0.2.0 and 0.3.0.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
INSTALL_SH="$ROOT/scripts/install.sh"
IMAGE_OLD="${CON10ER_TEST_IMAGE_OLD:-ghcr.io/callmetechie/con10er:0.2.0}"
IMAGE_NEW="${CON10ER_TEST_IMAGE_NEW:-ghcr.io/callmetechie/con10er:0.3.0}"
REGISTRY_IMAGE="${CON10ER_TEST_REGISTRY_IMAGE:-mirror.gcr.io/library/registry:2}"

ID="c10it$$"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/c10-install-test.XXXXXX")
WORK=$(cd "$WORK" && pwd)
REG_NAME="$ID-registry"
APP_NAME="$ID-server"
HTTP_PID=""
PULLED=()
PASS=0

free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'; }
REG_PORT=$(free_port)
WEB_PORT=$(free_port)
APP_PORT=$(free_port)
INST="$WORK/inst"

log() { printf '\n### %s\n' "$*"; }
ok() { PASS=$((PASS + 1)); printf 'ok   %s\n' "$*"; }
fail() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

cleanup() {
	set +e
	log "Aufräumen"
	if [ -f "$INST/compose.yaml" ]; then
		(cd "$INST" && docker compose down -v --remove-orphans >/dev/null 2>&1)
	fi
	docker rm -f "$APP_NAME" "$REG_NAME" >/dev/null 2>&1
	[ -z "$HTTP_PID" ] || kill "$HTTP_PID" 2>/dev/null
	for v in 0.2.0 0.3.0; do docker rmi "127.0.0.1:$REG_PORT/con10er:$v" >/dev/null 2>&1; done
	for img in "${PULLED[@]}"; do docker rmi "$img" >/dev/null 2>&1; done
	rm -rf "$WORK"
}
trap cleanup EXIT

for cmd in docker curl openssl python3 setsid; do
	command -v "$cmd" >/dev/null || fail "$cmd fehlt"
done
docker compose version >/dev/null || fail "docker compose fehlt"
[ "$(id -u)" = 0 ] || fail "bitte als root ausführen (Datenverzeichnis gehört 65532)"
if command -v shellcheck >/dev/null; then
	shellcheck --shell=sh "$INSTALL_SH" && ok "shellcheck install.sh"
fi

# Local traffic must not go through a proxy.
export NO_PROXY="127.0.0.1,localhost${NO_PROXY:+,$NO_PROXY}"
export no_proxy="$NO_PROXY"

log "Images und lokale Registry"
for img in "$IMAGE_OLD" "$IMAGE_NEW" "$REGISTRY_IMAGE"; do
	if ! docker image inspect "$img" >/dev/null 2>&1; then
		docker pull -q "$img" >/dev/null
		PULLED+=("$img")
	fi
done
docker run -d --name "$REG_NAME" -p "127.0.0.1:$REG_PORT:5000" "$REGISTRY_IMAGE" >/dev/null
for _ in $(seq 1 30); do curl -fsS "http://127.0.0.1:$REG_PORT/v2/" >/dev/null 2>&1 && break; sleep 0.5; done
docker tag "$IMAGE_OLD" "127.0.0.1:$REG_PORT/con10er:0.2.0"
docker tag "$IMAGE_NEW" "127.0.0.1:$REG_PORT/con10er:0.3.0"
docker push -q "127.0.0.1:$REG_PORT/con10er:0.2.0" >/dev/null
docker push -q "127.0.0.1:$REG_PORT/con10er:0.3.0" >/dev/null
# Remove the local tags so that install.sh really pulls from the registry.
docker rmi "127.0.0.1:$REG_PORT/con10er:0.2.0" "127.0.0.1:$REG_PORT/con10er:0.3.0" >/dev/null
ok "Registry 127.0.0.1:$REG_PORT mit 0.2.0 und 0.3.0"

log "Fake-Release über HTTPS"
SITE="$WORK/site"
mkdir -p "$SITE/api"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj "/CN=127.0.0.1" \
	-addext "subjectAltName=IP:127.0.0.1" -keyout "$WORK/key.pem" -out "$WORK/cert.pem" >/dev/null 2>&1
release() { # tag [broken]
	local dir="$SITE/download/$1"
	mkdir -p "$dir"
	sed "s#ghcr.io/callmetechie/con10er:#127.0.0.1:$REG_PORT/con10er:#" "$ROOT/deploy/docker-compose.yml" >"$dir/compose.yaml"
	(cd "$dir" && sha256sum compose.yaml >SHA256SUMS)
	if [ "${2:-}" = broken ]; then
		printf '# verändert\n' >>"$dir/compose.yaml"
	fi
}
latest() { printf '{\n  "tag_name": "%s",\n  "name": "CON10ER %s"\n}\n' "$1" "${1#v}" >"$SITE/api/latest.json"; }
release v0.2.0
release v0.3.0
release v0.9.9 broken
latest v0.2.0
cat >"$WORK/serve.py" <<'EOF'
import http.server, ssl, sys, functools
port, root, cert, key = int(sys.argv[1]), sys.argv[2], sys.argv[3], sys.argv[4]
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=root)
httpd = http.server.ThreadingHTTPServer(("127.0.0.1", port), handler)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(cert, key)
httpd.socket = ctx.wrap_socket(httpd.socket, server_side=True)
httpd.serve_forever()
EOF
python3 -I "$WORK/serve.py" "$WEB_PORT" "$SITE" "$WORK/cert.pem" "$WORK/key.pem" 2>"$WORK/http.log" &
HTTP_PID=$!
export CURL_CA_BUNDLE="$WORK/cert.pem"
for _ in $(seq 1 30); do curl -fsS "https://127.0.0.1:$WEB_PORT/api/latest.json" >/dev/null 2>&1 && break; sleep 0.2; done
curl -fsS "https://127.0.0.1:$WEB_PORT/api/latest.json" | grep -q v0.2.0 || fail "HTTPS-Server antwortet nicht"
ok "HTTPS-Server 127.0.0.1:$WEB_PORT"

export CON10ER_INSTALL_API="https://127.0.0.1:$WEB_PORT/api/latest.json"
export CON10ER_INSTALL_BASE="https://127.0.0.1:$WEB_PORT/download"
export CON10ER_CONTAINER_NAME="$APP_NAME"

run_install() { # log-file args...
	local out="$1"
	shift
	setsid -w sh "$INSTALL_SH" --dir "$INST" "$@" </dev/null >"$out" 2>&1
}
env_sum() { sha256sum "$INST/.env" | awk '{print $1}'; }
api() { curl -fsS --noproxy '*' "http://127.0.0.1:$APP_PORT$1"; }

log "1. Neuinstallation 0.2.0"
run_install "$WORK/run1.log" --port "$APP_PORT" --yes || { cat "$WORK/run1.log"; fail "Installation fehlgeschlagen"; }
cat "$WORK/run1.log"
[ "$(stat -c %a "$INST/.env")" = 600 ] || fail ".env hat nicht die Rechte 600"
ok ".env mit Rechten 600"
secret=$(sed -n 's/^CON10ER_SECRET_KEY=//p' "$INST/.env")
[ "$(printf '%s' "$secret" | base64 -d | wc -c)" = 32 ] || fail "CON10ER_SECRET_KEY ist kein 32-Byte-Schlüssel"
ok "Hauptschlüssel erzeugt (32 Byte)"
grep -qF "$secret" "$WORK/run1.log" && fail "Hauptschlüssel steht in der Ausgabe"
ok "Hauptschlüssel nicht in der Ausgabe"
grep -q "^CON10ER_VERSION=0.2.0$" "$INST/.env" || fail "CON10ER_VERSION fehlt"
[ "$(stat -c %u:%a "$INST/data")" = "65532:700" ] || fail "Datenverzeichnis: $(stat -c %u:%a "$INST/data")"
ok "Datenverzeichnis gehört 65532, Rechte 700"
[ "$(api /healthz)" = ok ] || fail "/healthz"
api /api/v1/system/info | grep -q '"version":"0.2.0"' || fail "Version nicht 0.2.0"
ok "gesund, Version 0.2.0 auf Port $APP_PORT"
[ -e "$INST/data/con10er.db" ] || fail "Datenbank nicht im Datenverzeichnis"
ok "Datenbank im Datenverzeichnis"

log "Ersten Administrator anlegen"
token=$(docker logs "$APP_NAME" 2>&1 | sed -n 's/.*"setup_token":"\([^"]*\)".*/\1/p' | tail -n 1)
[ -n "$token" ] || fail "kein Setup-Token"
code=$(curl -sS --noproxy '*' -o /dev/null -w '%{http_code}' -X POST "http://127.0.0.1:$APP_PORT/api/v1/auth/setup" \
	-H 'Content-Type: application/json' -H "Origin: http://127.0.0.1:$APP_PORT" \
	-d "{\"setupToken\":\"$token\",\"username\":\"admin\",\"password\":\"Installtest-Passwort-1\",\"displayName\":\"Admin\"}")
case "$code" in 200 | 201) ;; *) fail "Setup: HTTP $code" ;; esac
api /api/v1/auth/status | grep -q '"setupRequired":false' || fail "Setup nicht abgeschlossen"
ok "Administrator angelegt"

log "2. Zweiter Lauf (idempotent)"
before=$(env_sum)
cid=$(docker inspect --format '{{.Id}}' "$APP_NAME")
run_install "$WORK/run2.log" --yes || { cat "$WORK/run2.log"; fail "zweiter Lauf fehlgeschlagen"; }
cat "$WORK/run2.log"
grep -q "ist aktuell" "$WORK/run2.log" || fail "zweiter Lauf meldet nicht 'aktuell'"
[ "$(env_sum)" = "$before" ] || fail ".env wurde geändert"
[ "$(docker inspect --format '{{.Id}}' "$APP_NAME")" = "$cid" ] || fail "Container wurde neu erstellt"
grep -q "Setup-Token" "$WORK/run2.log" && fail "Setup-Token-Hinweis trotz abgeschlossener Einrichtung"
ok "nichts geändert, Container unverändert"

log "3. Falsche Prüfsumme beim Update (Abbruch)"
if run_install "$WORK/run3.log" --update --version v0.9.9 --yes; then
	cat "$WORK/run3.log"
	fail "Update mit falscher Prüfsumme lief durch"
fi
cat "$WORK/run3.log"
grep -q "Prüfsumme von compose.yaml stimmt nicht" "$WORK/run3.log" || fail "keine Prüfsummen-Meldung"
[ "$(env_sum)" = "$before" ] || fail ".env nach Abbruch geändert"
[ "$(api /healthz)" = ok ] || fail "Server nach Abbruch nicht gesund"
ok "abgebrochen, .env unverändert, Server läuft weiter"

log "4. Update auf 0.3.0"
latest v0.3.0
run_install "$WORK/run4.log" --update --yes || { cat "$WORK/run4.log"; fail "Update fehlgeschlagen"; }
cat "$WORK/run4.log"
grep -q "^CON10ER_VERSION=0.3.0$" "$INST/.env" || fail "CON10ER_VERSION nicht 0.3.0"
[ "$(sed -n 's/^CON10ER_SECRET_KEY=//p' "$INST/.env")" = "$secret" ] || fail "Hauptschlüssel geändert"
[ -f "$INST/compose.yaml.bak" ] || fail "keine Sicherung der compose.yaml"
api /api/v1/system/info | grep -q '"version":"0.3.0"' || fail "Version nicht 0.3.0"
api /api/v1/auth/status | grep -q '"setupRequired":false' || fail "Daten verloren (Einrichtung wieder nötig)"
ok "aktualisiert auf 0.3.0, Hauptschlüssel und Daten erhalten"

log "4b. Nach einem Update aus der Oberfläche (.env noch alt)"
sed -i 's/^CON10ER_VERSION=.*/CON10ER_VERSION=0.2.0/' "$INST/.env"
run_install "$WORK/run4b.log" --yes || { cat "$WORK/run4b.log"; fail "Lauf nach Selbst-Update fehlgeschlagen"; }
grep -q "auf die laufende Version 0.3.0 gesetzt" "$WORK/run4b.log" || { cat "$WORK/run4b.log"; fail "keine Angleichung der Version"; }
grep -q "^CON10ER_VERSION=0.3.0$" "$INST/.env" || fail "CON10ER_VERSION nicht angeglichen"
[ "$(stat -c %a "$INST/.env")" = 600 ] || fail ".env hat nach dem Angleichen nicht die Rechte 600"
api /api/v1/system/info | grep -q '"version":"0.3.0"' || fail "alte Version gestartet"
ok ".env an laufende Version angeglichen, kein Rückfall auf 0.2.0"

log "5. Downgrade wird abgelehnt"
if run_install "$WORK/run5.log" --version v0.2.0 --yes; then
	cat "$WORK/run5.log"
	fail "Downgrade lief durch"
fi
grep -q "Downgrade ist nicht möglich" "$WORK/run5.log" || { cat "$WORK/run5.log"; fail "keine Downgrade-Meldung"; }
ok "Downgrade abgelehnt"

log "6. Neuinstallation mit falscher Prüfsumme"
if env -u CON10ER_CONTAINER_NAME setsid -w sh "$INSTALL_SH" --dir "$WORK/inst2" --port "$(free_port)" --version v0.9.9 --yes </dev/null >"$WORK/run6.log" 2>&1; then
	cat "$WORK/run6.log"
	fail "Installation mit falscher Prüfsumme lief durch"
fi
grep -q "Prüfsumme von compose.yaml stimmt nicht" "$WORK/run6.log" || { cat "$WORK/run6.log"; fail "keine Prüfsummen-Meldung"; }
[ ! -e "$WORK/inst2" ] || fail "Verzeichnis trotz Abbruch angelegt"
ok "abgebrochen, nichts angelegt"

log "7. Ohne Terminal und ohne --yes"
if env -u CON10ER_CONTAINER_NAME setsid -w sh "$INSTALL_SH" --dir "$WORK/inst3" </dev/null >"$WORK/run7.log" 2>&1; then
	fail "lief ohne Terminal und ohne --yes"
fi
grep -q -- "--yes" "$WORK/run7.log" || { cat "$WORK/run7.log"; fail "kein Hinweis auf --yes"; }
ok "bricht mit Hinweis auf --yes ab"

printf '\nAlle %d Prüfungen bestanden.\n' "$PASS"
