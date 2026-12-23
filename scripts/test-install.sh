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
#   - web interface address (CON10ER_BIND): all addresses by default; the old workaround
#     CON10ER_PORT=127.0.0.1:<port> gives correct URLs and a working setup check, with a compose.yaml
#     that knows CON10ER_BIND it is split into CON10ER_BIND/CON10ER_PORT (rest of .env unchanged,
#     mode 600); --bind on an existing installation; invalid --bind is refused
#   - wrong checksum (abort, nothing changes), downgrade (refused), fresh install with wrong checksum
#   - --edge with a domain on high ports (CON10ER_TEST_EDGE_HTTP_PORT/_HTTPS_PORT): Edge listens in the
#     container on :80/:443 as user 65532 without capabilities; the server's own HTTPS (port 443
#     preset) answers the domain, first alone, then shared with CON10ER Edge as entrance; login over
#     https://<domain> works; with --edge the web interface is published on 127.0.0.1 only (SSH tunnel
#     hint), a later run names https://<domain> instead of the hints for the setup, --bind all on that
#     installation warns with the command to go back (--local)
#   - --ipv6/--no-ipv6 on that installation: CON10ER joins and leaves its own network with IPv6 (or says
#     that Docker or the host cannot do it), the default network and a container in it stay as they are
#
# Needs: docker with compose v2, curl, openssl, python3, setsid (no terminal for install.sh), root (data directory belongs to 65532).
# Images: CON10ER_TEST_IMAGE_OLD (default ghcr.io/callmetechie/con10er:0.2.0) and
#         CON10ER_TEST_IMAGE_NEW (default ghcr.io/callmetechie/con10er:0.3.0); their own version
#         (con10er-server -version) must be 0.2.0 and 0.3.0.
#         CON10ER_TEST_IMAGE_EDGE (default ghcr.io/callmetechie/con10er:0.4.0): a version with CON10ER
#         Edge for the --edge run; CON10ER_TEST_EDGE=0 skips that run.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
INSTALL_SH="$ROOT/scripts/install.sh"
IMAGE_OLD="${CON10ER_TEST_IMAGE_OLD:-ghcr.io/callmetechie/con10er:0.2.0}"
IMAGE_NEW="${CON10ER_TEST_IMAGE_NEW:-ghcr.io/callmetechie/con10er:0.3.0}"
IMAGE_EDGE="${CON10ER_TEST_IMAGE_EDGE:-ghcr.io/callmetechie/con10er:0.4.0}"
TEST_EDGE="${CON10ER_TEST_EDGE:-1}"
REGISTRY_IMAGE="${CON10ER_TEST_REGISTRY_IMAGE:-mirror.gcr.io/library/registry:2}"

ID="c10it$$"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/c10-install-test.XXXXXX")
WORK=$(cd "$WORK" && pwd)
REG_NAME="$ID-registry"
APP_NAME="$ID-server"
EDGE_NAME="$ID-edge"
HTTP_PID=""
PULLED=()
PASS=0

free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'; }
REG_PORT=$(free_port)
WEB_PORT=$(free_port)
APP_PORT=$(free_port)
EDGE_APP_PORT=$(free_port)
EDGE_HTTP_PORT="${CON10ER_TEST_EDGE_HTTP_PORT:-$(free_port)}"
EDGE_HTTPS_PORT="${CON10ER_TEST_EDGE_HTTPS_PORT:-$(free_port)}"
EDGE_DOMAIN="con10er-edge.test"
INST="$WORK/inst"
INST_EDGE="$WORK/inst-edge"

log() { printf '\n### %s\n' "$*"; }
ok() { PASS=$((PASS + 1)); printf 'ok   %s\n' "$*"; }
fail() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

cleanup() {
	set +e
	log "Aufräumen"
	docker rm -f "$ID-other" >/dev/null 2>&1 # it is in a network of docker compose
	for d in "$INST" "$INST_EDGE"; do
		if [ -f "$d/compose.yaml" ]; then
			(cd "$d" && docker compose down -v --remove-orphans >/dev/null 2>&1)
		fi
	done
	docker rm -f "$APP_NAME" "$EDGE_NAME" "$REG_NAME" >/dev/null 2>&1
	[ -z "$HTTP_PID" ] || kill "$HTTP_PID" 2>/dev/null
	for v in 0.2.0 0.3.0 0.4.0; do docker rmi "127.0.0.1:$REG_PORT/con10er:$v" >/dev/null 2>&1; done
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
images=("$IMAGE_OLD" "$IMAGE_NEW" "$REGISTRY_IMAGE")
[ "$TEST_EDGE" = 0 ] || images+=("$IMAGE_EDGE")
for img in "${images[@]}"; do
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
if [ "$TEST_EDGE" != 0 ]; then
	docker tag "$IMAGE_EDGE" "127.0.0.1:$REG_PORT/con10er:0.4.0"
	docker push -q "127.0.0.1:$REG_PORT/con10er:0.4.0" >/dev/null
	docker rmi "127.0.0.1:$REG_PORT/con10er:0.4.0" >/dev/null
fi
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
release v0.4.0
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
# host_ips prints the host addresses on which a container publishes 8080/tcp ("" = all addresses).
host_ips() {
	docker inspect --format '{{range $p, $b := .HostConfig.PortBindings}}{{if eq $p "8080/tcp"}}{{range $b}}{{.HostIp}};{{end}}{{end}}{{end}}' "$1"
}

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
grep -q "^CON10ER_BIND=$" "$INST/.env" || fail "CON10ER_BIND ist nicht leer: $(grep CON10ER_BIND "$INST/.env")"
[ "$(host_ips "$APP_NAME")" = ";" ] || fail "Port nicht auf allen Adressen veröffentlicht: $(host_ips "$APP_NAME")"
grep -q "ssh -L" "$WORK/run1.log" && fail "SSH-Tunnel-Hinweis ohne lokale Bindung"
ok "ohne --edge/--domain: Weboberfläche auf allen Adressen (IPv4 und IPv6), CON10ER_BIND leer"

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

log "4c. Alter Workaround CON10ER_PORT=127.0.0.1:<port> mit alter compose.yaml"
cp "$INST/compose.yaml" "$WORK/compose.new"
# compose.yaml before CON10ER_BIND: the port line without the address and no mention of CON10ER_BIND.
# shellcheck disable=SC2016 # the compose interpolation is literal text here
sed -e 's#"${CON10ER_BIND:+${CON10ER_BIND}:}#"#' -e '/CON10ER_BIND/d' "$WORK/compose.new" >"$INST/compose.yaml"
grep -q 'CON10ER_BIND' "$INST/compose.yaml" && fail "alte compose.yaml enthält CON10ER_BIND"
sed -i -e '/CON10ER_BIND/d' -e "s/^CON10ER_PORT=.*/CON10ER_PORT=127.0.0.1:$APP_PORT/" "$INST/.env"
(cd "$INST" && docker compose up -d >/dev/null 2>&1) || fail "Workaround-Start fehlgeschlagen"
[ "$(host_ips "$APP_NAME")" = "127.0.0.1;" ] || fail "Workaround bindet nicht 127.0.0.1: $(host_ips "$APP_NAME")"
for _ in $(seq 1 60); do [ "$(api /healthz 2>/dev/null)" = ok ] && break; sleep 1; done
before=$(env_sum)
run_install "$WORK/run4c.log" --yes || { cat "$WORK/run4c.log"; fail "Lauf mit Workaround fehlgeschlagen"; }
cat "$WORK/run4c.log"
grep -q "127.0.0.1:127.0.0.1" "$WORK/run4c.log" && fail "kaputte URL mit doppelter Adresse"
grep -qF "ssh -L $APP_PORT:127.0.0.1:$APP_PORT " "$WORK/run4c.log" || fail "kein SSH-Tunnel-Befehl"
grep -qF "http://localhost:$APP_PORT" "$WORK/run4c.log" || fail "keine Adresse http://localhost:$APP_PORT"
grep -q "Setup-Token" "$WORK/run4c.log" && fail "Setup-Prüfung schlägt fehl (Setup-Token-Hinweis trotz Admin)"
[ "$(env_sum)" = "$before" ] || fail ".env geändert, obwohl compose.yaml CON10ER_BIND nicht kennt"
ok "alte compose.yaml: URLs und Setup-Prüfung korrekt, .env unverändert"

log "4d. Aufteilen in CON10ER_BIND und CON10ER_PORT"
cp "$WORK/compose.new" "$INST/compose.yaml"
grep -v -e '^CON10ER_PORT=' "$INST/.env" >"$WORK/env.rest.before"
run_install "$WORK/run4d.log" --yes || { cat "$WORK/run4d.log"; fail "Lauf mit Aufteilung fehlgeschlagen"; }
cat "$WORK/run4d.log"
grep -q "aufgeteilt" "$WORK/run4d.log" || fail "keine Meldung zur Aufteilung"
grep -q "^CON10ER_BIND=127.0.0.1$" "$INST/.env" || fail "CON10ER_BIND nicht 127.0.0.1"
grep -q "^CON10ER_PORT=$APP_PORT$" "$INST/.env" || fail "CON10ER_PORT nicht $APP_PORT"
[ "$(grep -c '^CON10ER_PORT=' "$INST/.env")" = 1 ] || fail "CON10ER_PORT mehrfach"
grep -v -e '^CON10ER_PORT=' -e '^CON10ER_BIND=' "$INST/.env" | cmp -s - "$WORK/env.rest.before" || fail "übrige .env geändert"
[ "$(stat -c %a "$INST/.env")" = 600 ] || fail ".env hat nach dem Aufteilen nicht die Rechte 600"
[ "$(host_ips "$APP_NAME")" = "127.0.0.1;" ] || fail "nach dem Aufteilen nicht mehr 127.0.0.1: $(host_ips "$APP_NAME")"
grep -q "127.0.0.1:127.0.0.1" "$WORK/run4d.log" && fail "kaputte URL nach dem Aufteilen"
grep -q "Setup-Token" "$WORK/run4d.log" && fail "Setup-Prüfung nach dem Aufteilen fehlgeschlagen"
[ "$(api /healthz)" = ok ] || fail "Server nach dem Aufteilen nicht gesund"
before=$(env_sum)
run_install "$WORK/run4d2.log" --yes || { cat "$WORK/run4d2.log"; fail "Lauf nach Aufteilung fehlgeschlagen"; }
[ "$(env_sum)" = "$before" ] || fail ".env beim nächsten Lauf erneut geändert"
ok "CON10ER_BIND=127.0.0.1, CON10ER_PORT=$APP_PORT, Rest der .env unverändert, Rechte 600, Adresse gleich"

log "4e. --bind auf bestehender Installation"
if run_install "$WORK/run4e0.log" --bind 999.1.1.1 --yes; then fail "ungültige Adresse angenommen"; fi
grep -q "Ungültige Adresse für --bind" "$WORK/run4e0.log" || { cat "$WORK/run4e0.log"; fail "keine Meldung zu --bind"; }
run_install "$WORK/run4e.log" --bind all --yes || { cat "$WORK/run4e.log"; fail "--bind all fehlgeschlagen"; }
cat "$WORK/run4e.log"
grep -q "^CON10ER_BIND=$" "$INST/.env" || fail "CON10ER_BIND nicht leer nach --bind all"
[ "$(host_ips "$APP_NAME")" = ";" ] || fail "nach --bind all nicht auf allen Adressen: $(host_ips "$APP_NAME")"
grep -q "von überall erreichbar" "$WORK/run4e.log" && fail "Edge-Warnung ohne Edge"
[ "$(api /healthz)" = ok ] || fail "Server nach --bind all nicht gesund"
ok "ungültige Adresse abgelehnt, --bind all veröffentlicht wieder auf allen Adressen"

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

if [ "$TEST_EDGE" = 0 ]; then
	printf '\nAlle %d Prüfungen bestanden (ohne --edge).\n' "$PASS"
	exit 0
fi

log "8. Neuinstallation mit --edge und Domain (Edge-Ports $EDGE_HTTP_PORT/$EDGE_HTTPS_PORT)"
if ! CON10ER_CONTAINER_NAME="$EDGE_NAME" CON10ER_EDGE_HTTP_PORT="$EDGE_HTTP_PORT" CON10ER_EDGE_HTTPS_PORT="$EDGE_HTTPS_PORT" \
	setsid -w sh "$INSTALL_SH" --dir "$INST_EDGE" --port "$EDGE_APP_PORT" --domain "$EDGE_DOMAIN" --edge --version v0.4.0 --yes \
	</dev/null >"$WORK/run8.log" 2>&1; then
	cat "$WORK/run8.log"
	fail "Installation mit --edge fehlgeschlagen"
fi
cat "$WORK/run8.log"
grep -Eq "^COMPOSE_FILE=compose.yaml:compose.edge.yaml(:compose.ipv6.yaml)?$" "$INST_EDGE/.env" || fail "COMPOSE_FILE fehlt"
grep -q "^CON10ER_EDGE_HTTP_PORT=$EDGE_HTTP_PORT$" "$INST_EDGE/.env" || fail "CON10ER_EDGE_HTTP_PORT fehlt"
grep -q "^CON10ER_EDGE_HTTPS_PORT=$EDGE_HTTPS_PORT$" "$INST_EDGE/.env" || fail "CON10ER_EDGE_HTTPS_PORT fehlt"
grep -q "^CON10ER_PUBLIC_URL=https://$EDGE_DOMAIN$" "$INST_EDGE/.env" || fail "CON10ER_PUBLIC_URL fehlt"
grep -q "Domains › Eingang auf CON10ER Edge" "$WORK/run8.log" || fail "kein Hinweis auf den Eingang"
grep -q "Einstellungen › Server & TLS: HTTPS für $EDGE_DOMAIN einschalten" "$WORK/run8.log" || fail "kein Hinweis auf HTTPS"
ok ".env mit Edge-Ports, Hinweise auf Server & TLS und Domains › Eingang"
grep -q "^CON10ER_BIND=127.0.0.1$" "$INST_EDGE/.env" || fail "CON10ER_BIND mit --edge nicht 127.0.0.1"
[ "$(host_ips "$EDGE_NAME")" = "127.0.0.1;" ] || fail "Weboberfläche mit --edge nicht nur auf 127.0.0.1: $(host_ips "$EDGE_NAME")"
grep -qF "ssh -L $EDGE_APP_PORT:127.0.0.1:$EDGE_APP_PORT " "$WORK/run8.log" || fail "kein SSH-Tunnel-Befehl (Edge)"
grep -qF "http://localhost:$EDGE_APP_PORT" "$WORK/run8.log" || fail "keine Adresse http://localhost (Edge)"
grep -q "von überall erreichbar" "$WORK/run8.log" && fail "Warnung trotz lokaler Bindung"
ok "mit --edge: Weboberfläche nur auf 127.0.0.1, SSH-Tunnel-Hinweis"
docker port "$EDGE_NAME" 80/tcp | grep -q ":$EDGE_HTTP_PORT$" || fail "Port 80 im Container nicht veröffentlicht: $(docker port "$EDGE_NAME")"
docker port "$EDGE_NAME" 443/tcp | grep -q ":$EDGE_HTTPS_PORT$" || fail "Port 443 im Container nicht veröffentlicht: $(docker port "$EDGE_NAME")"
[ "$(docker inspect --format '{{.Config.User}}' "$EDGE_NAME")" != "" ] || fail "Container läuft als root"
[ "$(docker inspect --format '{{json .HostConfig.CapAdd}}' "$EDGE_NAME")" = null ] || fail "Container hat zusätzliche Capabilities"
docker inspect --format '{{json .HostConfig.CapDrop}}' "$EDGE_NAME" | grep -q ALL || fail "cap_drop ALL fehlt"
ok "Host $EDGE_HTTP_PORT → 80 und $EDGE_HTTPS_PORT → 443, Benutzer 65532 ohne Capabilities"

eapi() { curl -fsS --noproxy '*' -b "$WORK/edge.jar" -c "$WORK/edge.jar" -H 'Content-Type: application/json' \
	-H "Origin: http://127.0.0.1:$EDGE_APP_PORT" "$@"; }
token=$(docker logs "$EDGE_NAME" 2>&1 | sed -n 's/.*"setup_token":"\([^"]*\)".*/\1/p' | tail -n 1)
[ -n "$token" ] || fail "kein Setup-Token (Edge)"
eapi -o /dev/null -X POST "http://127.0.0.1:$EDGE_APP_PORT/api/v1/auth/setup" \
	-d "{\"setupToken\":\"$token\",\"username\":\"admin\",\"password\":\"Installtest-Passwort-1\",\"displayName\":\"Admin\"}" ||
	fail "Setup (Edge)"
ok "Administrator angelegt (Edge)"

# HTTPS of the server for the domain: the port is preset to 443 (compose.edge.yaml).
eapi "http://127.0.0.1:$EDGE_APP_PORT/api/v1/system/tls" >"$WORK/tls.json" || fail "TLS-Einstellungen nicht lesbar"
grep -q '"httpsPort":443' "$WORK/tls.json" || { cat "$WORK/tls.json"; fail "HTTPS-Port ist nicht mit 443 vorbelegt"; }
ok "HTTPS-Port 443 vorbelegt"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj "/CN=$EDGE_DOMAIN" \
	-addext "subjectAltName=DNS:$EDGE_DOMAIN" -keyout "$WORK/edge-key.pem" -out "$WORK/edge-cert.pem" >/dev/null 2>&1
python3 -I - "$WORK/edge-cert.pem" "$WORK/edge-key.pem" >"$WORK/tls-put.json" <<'PY'
import json, sys
print(json.dumps({"mode": "custom", "httpsPort": 443, "httpPort": 80, "redirect": True, "hsts": False, "certSource": "upload",
                  "certificatePem": open(sys.argv[1]).read(), "privateKeyPem": open(sys.argv[2]).read()}))
PY
eapi -o /dev/null -X PUT "http://127.0.0.1:$EDGE_APP_PORT/api/v1/system/tls" --data-binary "@$WORK/tls-put.json" ||
	fail "HTTPS im Server nicht eingeschaltet"
dom() { # scheme port path [curl args]
	local scheme="$1" port="$2" path="$3"
	shift 3
	curl -sS --noproxy '*' --cacert "$WORK/edge-cert.pem" --resolve "$EDGE_DOMAIN:$port:127.0.0.1" "$@" "$scheme://$EDGE_DOMAIN:$port$path"
}
check_domain() { # label
	local status loc
	for _ in $(seq 1 30); do
		status=$(dom https "$EDGE_HTTPS_PORT" /api/v1/auth/status 2>/dev/null) && break
		sleep 1
	done
	printf '%s' "$status" | grep -q '"setupRequired":false' || fail "$1: https://$EDGE_DOMAIN antwortet nicht ($status)"
	loc=$(dom http "$EDGE_HTTP_PORT" /login -o /dev/null -w '%{http_code} %{redirect_url}')
	[ "$loc" = "308 https://$EDGE_DOMAIN/login" ] || fail "$1: Weiterleitung auf HTTPS: $loc"
	ok "$1: https://$EDGE_DOMAIN mit eigenem Zertifikat, http → 308 https://$EDGE_DOMAIN/login"
}
check_domain "HTTPS im Server allein"

# First setup over the domain: log in over https://<domain> (the plain port now redirects to HTTPS, too).
origin="Origin: https://$EDGE_DOMAIN:$EDGE_HTTPS_PORT"
code=$(dom https "$EDGE_HTTPS_PORT" /api/v1/auth/login -o /dev/null -w '%{http_code}' -c "$WORK/edge-https.jar" -X POST \
	-H 'Content-Type: application/json' -H "$origin" -d '{"username":"admin","password":"Installtest-Passwort-1"}')
[ "$code" = 200 ] || fail "Anmeldung über https://$EDGE_DOMAIN: HTTP $code"
dom https "$EDGE_HTTPS_PORT" /api/v1/auth/status -b "$WORK/edge-https.jar" | grep -q '"authenticated":true' ||
	fail "Sitzung über https://$EDGE_DOMAIN gilt nicht"
ok "Anmeldung über https://$EDGE_DOMAIN"

# CON10ER Edge as entrance: it takes 80/443 in the container and hands the domain to the server.
code=$(dom https "$EDGE_HTTPS_PORT" /api/v1/ingress -o /dev/null -w '%{http_code}' -b "$WORK/edge-https.jar" -X PUT \
	-H 'Content-Type: application/json' -H "$origin" -d '{"mode":"edge"}') || code="cut"
# The server gives its ports away while it answers; on a slow host that cuts the answer. The probe decides.
[ "$code" = 200 ] || [ "$code" = cut ] || fail "Eingang Edge: HTTP $code"
probe=""
for _ in $(seq 1 90); do
	probe=$(dom http "$EDGE_HTTP_PORT" /.con10er-edge/probe 2>/dev/null || true)
	case "$probe" in *'"edge":"con10er"'*) break ;; esac
	sleep 1
done
case "$probe" in *'"edge":"con10er"'*) ;; *) fail "CON10ER Edge antwortet nicht auf Port 80 im Container ($probe)" ;; esac
dom https "$EDGE_HTTPS_PORT" /.con10er-edge/probe | grep -q '"edge":"con10er"' || fail "CON10ER Edge antwortet nicht auf Port 443 im Container"
ok "CON10ER Edge bedient 80/443 im Container"
check_domain "Mit CON10ER Edge"
dom https "$EDGE_HTTPS_PORT" /api/v1/auth/status -b "$WORK/edge-https.jar" | grep -q '"authenticated":true' ||
	fail "Sitzung über Edge gilt nicht"
ok "Sitzung über https://$EDGE_DOMAIN bleibt mit Edge gültig"

log "9. Zweiter Lauf mit --edge (idempotent, Hinweis bleibt)"
before=$(sha256sum "$INST_EDGE/.env" | awk '{print $1}')
CON10ER_CONTAINER_NAME="$EDGE_NAME" setsid -w sh "$INSTALL_SH" --dir "$INST_EDGE" --version v0.4.0 --yes </dev/null >"$WORK/run9.log" 2>&1 ||
	{ cat "$WORK/run9.log"; fail "zweiter Lauf (Edge) fehlgeschlagen"; }
grep -q "ist aktuell" "$WORK/run9.log" || { cat "$WORK/run9.log"; fail "zweiter Lauf (Edge) meldet nicht 'aktuell'"; }
grep -q "Ports $EDGE_HTTP_PORT (HTTP) und $EDGE_HTTPS_PORT (HTTPS)" "$WORK/run9.log" || { cat "$WORK/run9.log"; fail "Edge-Hinweis fehlt"; }
[ "$(sha256sum "$INST_EDGE/.env" | awk '{print $1}')" = "$before" ] || fail ".env (Edge) wurde geändert"
grep -q "Weboberfläche: https://$EDGE_DOMAIN\$" "$WORK/run9.log" || { cat "$WORK/run9.log"; fail "die öffentliche Adresse fehlt in der Abschlussausgabe"; }
grep -q -e "Solange HTTPS aus ist" -e "ssh -L" -e "Server & TLS: HTTPS" "$WORK/run9.log" && { cat "$WORK/run9.log"; fail "Hinweise zum Einrichten, obwohl HTTPS läuft"; }
ok "nichts geändert, Edge-Ports aus der .env, Abschlussausgabe nennt https://$EDGE_DOMAIN"

log "10. --edge mit öffentlicher Weboberfläche warnt, --local stellt zurück"
CON10ER_CONTAINER_NAME="$EDGE_NAME" setsid -w sh "$INSTALL_SH" --dir "$INST_EDGE" --version v0.4.0 --bind all --yes </dev/null >"$WORK/run10.log" 2>&1 ||
	{ cat "$WORK/run10.log"; fail "--bind all (Edge) fehlgeschlagen"; }
cat "$WORK/run10.log"
[ "$(host_ips "$EDGE_NAME")" = ";" ] || fail "nach --bind all (Edge) nicht auf allen Adressen: $(host_ips "$EDGE_NAME")"
grep -q "von überall erreichbar" "$WORK/run10.log" || fail "keine Warnung bei öffentlicher Weboberfläche mit Edge"
grep -qF -- "--dir $INST_EDGE --update --local" "$WORK/run10.log" || fail "kein Befehl zum Umstellen in der Warnung"
grep -q "Setup-Token" "$WORK/run10.log" && fail "Setup-Token-Hinweis trotz Admin (Port leitet auf HTTPS um)"
CON10ER_CONTAINER_NAME="$EDGE_NAME" setsid -w sh "$INSTALL_SH" --dir "$INST_EDGE" --version v0.4.0 --update --local --yes </dev/null >"$WORK/run10b.log" 2>&1 ||
	{ cat "$WORK/run10b.log"; fail "--local (Edge) fehlgeschlagen"; }
grep -q "^CON10ER_BIND=127.0.0.1$" "$INST_EDGE/.env" || fail "CON10ER_BIND nach --local nicht 127.0.0.1"
[ "$(host_ips "$EDGE_NAME")" = "127.0.0.1;" ] || fail "nach --local nicht 127.0.0.1: $(host_ips "$EDGE_NAME")"
grep -q "von überall erreichbar" "$WORK/run10b.log" && fail "Warnung nach --local"
grep -q "Setup-Token" "$WORK/run10b.log" && fail "Setup-Token-Hinweis trotz Admin nach --local"
dom https "$EDGE_HTTPS_PORT" /api/v1/auth/status | grep -q '"setupRequired":false' || fail "https://$EDGE_DOMAIN nach --local nicht erreichbar"
ok "Warnung mit Befehl, --local veröffentlicht wieder nur auf 127.0.0.1, HTTPS über Edge läuft weiter"

log "11. Eigenes Netz mit IPv6 an und aus, ein fremder Container im Standardnetz bleibt unberührt"
run11() { # log-file args...
	local out="$1"
	shift
	CON10ER_CONTAINER_NAME="$EDGE_NAME" setsid -w sh "$INSTALL_SH" --dir "$INST_EDGE" --version v0.4.0 --yes "$@" </dev/null >"$out" 2>&1 ||
		{ cat "$out"; fail "install.sh $* fehlgeschlagen"; }
}
edge_nets() { docker inspect --format '{{range $n, $e := .NetworkSettings.Networks}}{{$n}} {{end}}' "$EDGE_NAME"; }
default_net=$(edge_nets | tr ' ' '\n' | grep '_default$')
docker run -d --name "$ID-other" --network "$default_net" --entrypoint /bin/registry "$REGISTRY_IMAGE" serve /etc/docker/registry/config.yml >/dev/null
net_id=$(docker network inspect --format '{{.Id}}' "$default_net")
run11 "$WORK/run11a.log" --update --no-ipv6
grep -q "^CON10ER_IPV6=off$" "$INST_EDGE/.env" || fail "--no-ipv6 steht nicht in der .env"
grep -q "compose.ipv6.yaml" <(grep '^COMPOSE_FILE=' "$INST_EDGE/.env") && fail "COMPOSE_FILE nennt nach --no-ipv6 noch compose.ipv6.yaml"
case "$(edge_nets)" in *_ipv6*) fail "nach --no-ipv6 noch im IPv6-Netz: $(edge_nets)" ;; esac
run11 "$WORK/run11b.log" --update --ipv6
if docker network create --ipv6 "$ID-probe" >/dev/null 2>&1 && docker network rm "$ID-probe" >/dev/null &&
	[ "$(docker version --format '{{.Server.Version}}' | cut -d. -f1)" -ge 28 ]; then
	grep -q "^COMPOSE_FILE=compose.yaml:compose.edge.yaml:compose.ipv6.yaml$" "$INST_EDGE/.env" || fail "COMPOSE_FILE ohne compose.ipv6.yaml"
	case "$(edge_nets)" in *_ipv6*) ;; *) fail "nicht im IPv6-Netz: $(edge_nets)" ;; esac
	ok "--ipv6: CON10ER zusätzlich im Netz mit IPv6"
else
	grep -q "Kein eigenes Netz mit IPv6" "$WORK/run11b.log" || { cat "$WORK/run11b.log"; fail "kein Hinweis, dass es hier nicht geht"; }
	ok "--ipv6: Docker oder der Host kann es nicht, CON10ER läuft wie bisher"
fi
[ "$(docker network inspect --format '{{.Id}}' "$default_net")" = "$net_id" ] || fail "das Standardnetz wurde neu angelegt"
[ "$(docker inspect --format '{{.State.Running}}' "$ID-other")" = true ] || fail "der fremde Container läuft nicht mehr"
dom https "$EDGE_HTTPS_PORT" /api/v1/auth/status | grep -q '"setupRequired":false' || fail "https://$EDGE_DOMAIN nicht erreichbar"
ok "Standardnetz und fremder Container unverändert"

printf '\nAlle %d Prüfungen bestanden.\n' "$PASS"
