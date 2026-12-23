#!/bin/sh
# CON10ER – Installation und Update mit Docker Compose
#
#   curl -fsSL https://con10er.com/install.sh | sh
#   curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --port 8080
#   sh install.sh [--dir /opt/con10er] [--port 8080] [--bind ADRESSE | --local]
#                 [--domain con10er.example.com] [--edge] [--ipv6 | --no-ipv6] [--version vX.Y.Z]
#                 [--yes] [--update]
#
# Das Skript lädt compose.yaml des Releases von GitHub, prüft sie gegen SHA256SUMS des Releases,
# legt Installationsverzeichnis, Datenverzeichnis und .env (mit einmalig erzeugtem Hauptschlüssel)
# an und startet CON10ER. Ein erneuter Aufruf erkennt die Installation und aktualisiert sie nach
# Rückfrage; .env und Daten werden nie überschrieben. Docker installiert es nicht.
#
# Dokumentation: docs/installation.md bzw. Handbuch › Erste Schritte › Installation.
#
# --edge: CON10ER Edge (und das HTTPS des Servers) lauscht im Container auf :80 und :443; der Host
# veröffentlicht CON10ER_EDGE_HTTP_PORT (Standard 80) und CON10ER_EDGE_HTTPS_PORT (Standard 443) dorthin.
# Beide Variablen übernimmt das Skript bei der Installation in die .env (z. B. für Tests auf hohen Ports).
# Nach der Installation lauscht CON10ER im Container nur auf :8080 (HTTP); 80/443 bedient es erst, wenn
# HTTPS (Einstellungen › Server & TLS) bzw. der Eingang (Domains › Eingang) eingeschaltet ist.
#
# CON10ER_BIND: Host-Adresse, auf der Docker den Port der Weboberfläche veröffentlicht (leer = alle
# Adressen, IPv4 und IPv6). Mit --edge oder --domain ist der Standard 127.0.0.1 (Zugriff per SSH-Tunnel,
# bis HTTPS läuft), sonst leer; --bind und --local überschreiben das. Docker veröffentlicht Ports an
# der Firewall des Hosts vorbei. Ältere .env mit CON10ER_PORT=ADRESSE:PORT teilt das Skript auf.
#
# IPv6: Docker veröffentlicht Ports auch auf IPv6. Hat der Container selbst keine IPv6-Adresse, kommen
# alle IPv6-Besucher mit der Adresse des Docker-Netzes an. Kann Docker es (ab Version 28, IPv6 auf dem
# Host), hängt das Skript CON10ER bei einer neuen Installation deshalb zusätzlich an ein eigenes Netz mit
# IPv6 (compose.ipv6.yaml), bei einer bestehenden nur mit --ipv6. Das vorhandene Netz bleibt dabei, wie es
# ist: Andere Container darin merken nichts. --no-ipv6 schaltet ab.
#
# Nur für Tests (scripts/test-install.sh): CON10ER_INSTALL_API (URL von releases/latest),
# CON10ER_INSTALL_BASE (Basis der Release-Downloads), CON10ER_CONTAINER_NAME. Auch dort nur https.

set -eu

# The whole script is wrapped in functions and only main at the very end runs anything, so a download
# that breaks off in the middle (curl | sh) never executes half a script.

REPO="CallMeTechie/CON10ER"
API_URL="${CON10ER_INSTALL_API:-https://api.github.com/repos/${REPO}/releases/latest}"
BASE_URL="${CON10ER_INSTALL_BASE:-https://github.com/${REPO}/releases/download}"
DOCS_URL="https://github.com/${REPO}/blob/main/docs/handbuch/de/erste-schritte/installation.md"
DOCKER_DOCS_URL="https://docs.docker.com/engine/install/"
DEFAULT_DIR="/opt/con10er"
DEFAULT_PORT="8080"
EDGE_HTTP_PORT="${CON10ER_EDGE_HTTP_PORT:-80}"
EDGE_HTTPS_PORT="${CON10ER_EDGE_HTTPS_PORT:-443}"
DATA_UID="65532" # user nonroot of the distroless image
MIN_DOCKER_MAJOR=24
MIN_IPV6_MAJOR=28 # assigns IPv6 subnets by itself and reports them in a form CON10ER can read

OPT_DIR=""
OPT_PORT=""
OPT_BIND=""
OPT_BIND_SET=0
OPT_DOMAIN=""
OPT_EDGE=0
OPT_IPV6="" # empty: decide by itself, 1: --ipv6, 0: --no-ipv6
OPT_VERSION=""
OPT_YES=0
OPT_UPDATE=0

USE_SUDO=0
TMP_DIR=""
engine=""
IPV6_WHY=""
TTY=0

say() { printf '%s\n' "$*"; }
step() { printf '==> %s\n' "$*"; }
warn() { printf 'Achtung: %s\n' "$*" >&2; }
die() {
	printf 'Fehler: %s\n' "$*" >&2
	exit 1
}
have() { command -v "$1" >/dev/null 2>&1; }

usage() {
	cat <<'EOF'
CON10ER installieren oder aktualisieren (Docker Compose)

Aufruf:
  curl -fsSL https://con10er.com/install.sh | sh
  curl -fsSL https://con10er.com/install.sh | sh -s -- [Optionen]
  sh install.sh [Optionen]

Optionen:
  --dir PFAD        Installationsverzeichnis (Standard: /opt/con10er)
  --port PORT       Port der Weboberfläche auf dem Host (Standard: 8080)
  --bind ADRESSE    Host-Adresse für die Weboberfläche, z. B. 127.0.0.1, 192.168.1.10 oder ::1;
                    all = alle Adressen (Standard ohne --edge/--domain; mit ihnen 127.0.0.1)
  --local           Weboberfläche nur auf diesem Server (= --bind 127.0.0.1), Zugriff per SSH-Tunnel
  --domain NAME     Domain, unter der CON10ER erreichbar sein soll (z. B. con10er.example.com)
  --edge            Ports 80 und 443 für CON10ER Edge und das HTTPS des Servers veröffentlichen
  --ipv6            CON10ER an ein eigenes Docker-Netz mit IPv6 hängen, damit es die echten Adressen von
                    IPv6-Besuchern sieht (bei einer neuen Installation Standard, wenn Docker es kann)
  --no-ipv6         Das nicht tun bzw. rückgängig machen; das Skript merkt es sich in der .env
  --version vX.Y.Z  Diese Version statt der neuesten installieren
  --update          Bestehende Installation aktualisieren
  -y, --yes         Ohne Rückfragen (Standardwerte bzw. Optionen verwenden)
  -h, --help        Diese Hilfe

Ohne Terminal (z. B. in Automatisierung) ist --yes nötig. Bestehende .env und Daten werden nie
überschrieben; ein erneuter Aufruf aktualisiert nach Rückfrage auf die neueste Version.
--bind, --local, --ipv6 und --no-ipv6 wirken auch auf eine bestehende Installation.
EOF
}

# --- privileges -------------------------------------------------------------------------------

# asroot runs a command as root: directly as root, otherwise with sudo (if the script decided so).
asroot() {
	if [ "$USE_SUDO" = 1 ]; then
		sudo "$@"
	else
		"$@"
	fi
}

dk() { asroot docker "$@"; }

# compose runs docker compose in the installation directory (reads compose.yaml and .env there).
compose() {
	(cd "$INSTALL_DIR" && dk compose "$@")
}

# --- downloads (https only) -------------------------------------------------------------------

fetch() { # url file [accept-header]
	case "$1" in
	https://*) ;;
	*) die "Nur HTTPS-Downloads sind erlaubt: $1" ;;
	esac
	if have curl; then
		if [ $# -ge 3 ]; then
			curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 --retry 3 --connect-timeout 20 \
				-H "Accept: $3" -o "$2" "$1"
		else
			curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 --retry 3 --connect-timeout 20 \
				-o "$2" "$1"
		fi
	elif have wget; then
		if [ $# -ge 3 ]; then
			wget -q --https-only --tries=3 --timeout=20 --header="Accept: $3" -O "$2" "$1"
		else
			wget -q --https-only --tries=3 --timeout=20 -O "$2" "$1"
		fi
	else
		die "Weder curl noch wget gefunden. Bitte eins davon installieren."
	fi
}

sha256_of() {
	if have sha256sum; then
		sha256sum "$1" | awk '{print $1}'
	elif have shasum; then
		shasum -a 256 "$1" | awk '{print $1}'
	elif have openssl; then
		openssl dgst -sha256 "$1" | awk '{print $NF}'
	else
		die "Kein Programm für SHA-256 gefunden (sha256sum, shasum oder openssl)."
	fi
}

# --- versions -----------------------------------------------------------------------------------

valid_tag() {
	printf '%s\n' "$1" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$'
}

# version_cmp a b prints -1, 0 or 1 (semantic versions without leading v; a pre-release is older
# than the release itself).
version_cmp() {
	awk -v a="$1" -v b="$2" '
	function cmp(x, y,   xa, ya, xp, yp, i, n, m) {
		xp = ""; yp = ""
		if (index(x, "-")) { xp = substr(x, index(x, "-") + 1); x = substr(x, 1, index(x, "-") - 1) }
		if (index(y, "-")) { yp = substr(y, index(y, "-") + 1); y = substr(y, 1, index(y, "-") - 1) }
		split(x, xa, "."); split(y, ya, ".")
		for (i = 1; i <= 3; i++) {
			if (xa[i] + 0 < ya[i] + 0) return -1
			if (xa[i] + 0 > ya[i] + 0) return 1
		}
		if (xp == yp) return 0
		if (xp == "") return 1
		if (yp == "") return -1
		n = split(xp, xa, "."); m = split(yp, ya, ".")
		for (i = 1; i <= n; i++) {
			if (i > m) return 1
			if (xa[i] ~ /^[0-9]+$/ && ya[i] ~ /^[0-9]+$/) {
				if (xa[i] + 0 < ya[i] + 0) return -1
				if (xa[i] + 0 > ya[i] + 0) return 1
			} else if (xa[i] != ya[i]) return (xa[i] < ya[i]) ? -1 : 1
		}
		return (m > n) ? -1 : 0
	}
	BEGIN { print cmp(a, b) }'
}

resolve_tag() {
	if [ -n "$OPT_VERSION" ]; then
		case "$OPT_VERSION" in
		v*) TAG="$OPT_VERSION" ;;
		*) TAG="v$OPT_VERSION" ;;
		esac
		valid_tag "$TAG" || die "Ungültige Version: $OPT_VERSION (erwartet z. B. v0.4.0)"
		return
	fi
	fetch "$API_URL" "$TMP_DIR/release.json" "application/vnd.github+json" ||
		die "Neueste Version konnte nicht abgefragt werden ($API_URL). Mit --version vX.Y.Z kannst du sie angeben."
	TAG=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$TMP_DIR/release.json" | head -n 1)
	valid_tag "$TAG" || die "Antwort von GitHub enthält keine gültige Version."
}

# download_release fetches compose.yaml and SHA256SUMS of $TAG and checks the checksum.
download_release() {
	step "Lade compose.yaml von CON10ER ${TAG#v} und prüfe die Prüfsumme"
	fetch "$BASE_URL/$TAG/SHA256SUMS" "$TMP_DIR/SHA256SUMS" ||
		die "SHA256SUMS von $TAG konnte nicht geladen werden."
	fetch "$BASE_URL/$TAG/compose.yaml" "$TMP_DIR/compose.yaml" ||
		die "compose.yaml von $TAG konnte nicht geladen werden. Releases vor der Installation per Skript liefern sie nicht mit; installiere dann von Hand: $DOCS_URL"
	expected=$(awk '$2 == "compose.yaml" || $2 == "*compose.yaml" { print $1; exit }' "$TMP_DIR/SHA256SUMS")
	[ -n "$expected" ] || die "compose.yaml steht nicht in SHA256SUMS von $TAG."
	actual=$(sha256_of "$TMP_DIR/compose.yaml")
	if [ "$expected" != "$actual" ]; then
		die "Prüfsumme von compose.yaml stimmt nicht mit SHA256SUMS überein (erwartet $expected, erhalten $actual). Abbruch, nichts wurde geändert."
	fi
	say "    Prüfsumme in Ordnung (sha256 $actual)"
}

# --- interaction ------------------------------------------------------------------------------

detect_tty() {
	if (: </dev/tty) 2>/dev/null; then
		TTY=1
	fi
}

ask() { # question default -> REPLY
	REPLY=""
	if [ "$OPT_YES" = 1 ] || [ "$TTY" = 0 ]; then
		REPLY="$2"
		return
	fi
	if [ -n "$2" ]; then
		printf '%s [%s]: ' "$1" "$2" >/dev/tty
	else
		printf '%s: ' "$1" >/dev/tty
	fi
	read -r REPLY </dev/tty || REPLY=""
	[ -n "$REPLY" ] || REPLY="$2"
}

confirm() { # question default(j|n) -> exit status
	if [ "$OPT_YES" = 1 ]; then
		return 0
	fi
	[ "$TTY" = 1 ] || die "Keine Rückfrage möglich (kein Terminal). Mit --yes bestätigen."
	if [ "$2" = j ]; then
		printf '%s [J/n]: ' "$1" >/dev/tty
	else
		printf '%s [j/N]: ' "$1" >/dev/tty
	fi
	read -r answer </dev/tty || answer=""
	[ -n "$answer" ] || answer="$2"
	case "$answer" in
	j | J | ja | Ja | y | Y | yes) return 0 ;;
	*) return 1 ;;
	esac
}

# --- checks -----------------------------------------------------------------------------------

check_system() {
	[ "$(uname -s)" = Linux ] || die "CON10ER läuft nur auf Linux. Handbuch: $DOCS_URL"
	case "$(uname -m)" in
	x86_64 | amd64 | aarch64 | arm64) ;;
	*) die "Prozessor $(uname -m) wird nicht unterstützt (nur amd64 und arm64)." ;;
	esac

	if [ "$(id -u)" != 0 ]; then
		if have sudo; then
			USE_SUDO=1
			say "Für Docker und $INSTALL_DIR braucht das Skript root-Rechte; es fragt dafür über sudo."
			if [ "$TTY" = 1 ]; then
				# shellcheck disable=SC2024 # the redirect is only for the password prompt
				sudo -v </dev/tty || die "sudo ist fehlgeschlagen."
			else
				sudo -n true 2>/dev/null || die "sudo braucht ein Passwort, aber es gibt kein Terminal. Als root ausführen."
			fi
		elif ! docker info >/dev/null 2>&1; then
			die "Bitte als root, mit sudo oder als Mitglied der Gruppe docker ausführen."
		fi
	fi

	if ! have docker && [ "$USE_SUDO" = 0 ]; then
		die "Docker ist nicht installiert. Anleitung: $DOCKER_DOCS_URL – danach dieses Skript erneut starten. Handbuch: $DOCS_URL"
	fi
	if ! dk version >/dev/null 2>&1; then
		die "Docker ist nicht installiert oder läuft nicht (docker version schlägt fehl). Anleitung: $DOCKER_DOCS_URL · Handbuch: $DOCS_URL"
	fi
	if ! dk compose version >/dev/null 2>&1; then
		die "Docker Compose v2 (docker compose) fehlt. Installiere das Compose-Plugin: https://docs.docker.com/compose/install/linux/ · Handbuch: $DOCS_URL"
	fi
	engine=$(dk version --format '{{.Server.Version}}' 2>/dev/null || true)
	major=${engine%%.*}
	case "$major" in
	'' | *[!0-9]*) ;;
	*) if [ "$major" -lt "$MIN_DOCKER_MAJOR" ]; then
		warn "Docker Engine $engine ist älter als $MIN_DOCKER_MAJOR; CON10ER ist mit $MIN_DOCKER_MAJOR und neuer getestet."
	fi ;;
	esac
}

valid_port() {
	case "$1" in
	'' | *[!0-9]*) return 1 ;;
	esac
	[ "$1" -ge 1 ] && [ "$1" -le 65535 ]
}

valid_domain() {
	printf '%s\n' "$1" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$'
}

# normalize_bind prints the value for CON10ER_BIND: empty (all addresses) for "all", an IPv4 address
# as is, an IPv6 address in brackets (as docker compose needs it before the port). Fails otherwise.
normalize_bind() {
	case "$1" in
	all | '*') return 0 ;;
	localhost) say 127.0.0.1 && return 0 ;;
	esac
	if printf '%s\n' "$1" | grep -Eq '^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$'; then
		printf '%s\n' "$1" | awk -F. '{ for (i = 1; i <= 4; i++) if ($i > 255) exit 1 }' || return 1
		say "$1"
		return 0
	fi
	a=${1#\[}
	a=${a%\]}
	case "$a" in
	*:*:*) ;;
	*) return 1 ;;
	esac
	case "$a" in
	*[!0-9A-Fa-f:.]*) return 1 ;;
	esac
	say "[$a]"
}

# bind_kind prints public (all addresses), local (loopback) or address for a CON10ER_BIND value.
bind_kind() {
	case "$1" in
	'' | 0.0.0.0 | '[::]') say public ;;
	127.* | '[::1]') say local ;;
	*) say address ;;
	esac
}

bind_label() {
	case "$(bind_kind "$1")" in
	public) say "alle Adressen des Servers" ;;
	local) say "nur lokal ($1, Zugriff per SSH-Tunnel)" ;;
	*) say "nur $1" ;;
	esac
}

# split_port_value splits CON10ER_PORT into SP_ADDR and SP_PORT: before 0.4.1 the only way to
# restrict the address was CON10ER_PORT=ADDRESS:PORT (e.g. 127.0.0.1:8080 or [::1]:8080).
split_port_value() {
	SP_ADDR=""
	SP_PORT="$1"
	case "$1" in
	*:*)
		SP_ADDR=${1%:*}
		SP_PORT=${1##*:}
		;;
	esac
}

# port_in_use reports whether a TCP port is listening on this host (from /proc/net/tcp{,6}).
port_in_use() {
	hex=$(printf ':%04X' "$1")
	awk -v p="$hex" 'FNR > 1 && $4 == "0A" && substr($2, length($2) - 4) == p { found = 1 } END { exit !found }' \
		/proc/net/tcp /proc/net/tcp6 2>/dev/null
}

host_address() {
	addr=$(hostname -I 2>/dev/null | awk '{print $1}') || addr=""
	if [ -z "$addr" ] && have ip; then
		addr=$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -n 1) || addr=""
	fi
	[ -n "$addr" ] || addr="<server-ip>"
	say "$addr"
}

# env_get KEY prints the value of KEY from the installation's .env (without quotes).
env_get() {
	asroot sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1 | sed -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}

# env_set KEY VALUE replaces or appends KEY in .env and keeps the file mode 600.
env_set() {
	asroot cat "$ENV_FILE" >"$TMP_DIR/env.old"
	awk -v k="$1" -v v="$2" '
		index($0, k "=") == 1 { if (!done) print k "=" v; done = 1; next }
		{ print }
		END { if (!done) print k "=" v }' "$TMP_DIR/env.old" >"$TMP_DIR/env.new"
	asroot cp "$TMP_DIR/env.new" "$ENV_FILE"
	asroot chmod 600 "$ENV_FILE"
}

new_secret() {
	if have base64; then
		dd if=/dev/urandom bs=32 count=1 2>/dev/null | base64 | tr -d '\n'
	elif have openssl; then
		openssl rand -base64 32 | tr -d '\n'
	else
		die "Weder base64 noch openssl gefunden; der Hauptschlüssel kann nicht erzeugt werden."
	fi
}

# --- IPv6 -------------------------------------------------------------------------------------

# ipv6_available asks Docker for a network with IPv6 and removes it again: only that shows that the
# version, its settings and the host can do it. Without it nothing changes.
ipv6_available() {
	major=${engine%%.*}
	case "$major" in
	'' | *[!0-9]*)
		IPV6_WHY="die Docker-Version ist unbekannt"
		return 1
		;;
	esac
	if [ "$major" -lt "$MIN_IPV6_MAJOR" ]; then
		IPV6_WHY="Docker $engine ist zu alt dafür (nötig: $MIN_IPV6_MAJOR)"
		return 1
	fi
	probe="con10er-ipv6-probe-$$"
	if ! dk network create --ipv6 "$probe" >/dev/null 2>&1; then
		dk network rm "$probe" >/dev/null 2>&1 || true
		IPV6_WHY="Docker kann auf diesem Host kein Netz mit IPv6 anlegen"
		return 1
	fi
	dk network rm "$probe" >/dev/null 2>&1 || true
	return 0
}

write_ipv6_file() {
	cat >"$TMP_DIR/compose.ipv6.yaml" <<'EOF'
# Angelegt von install.sh (--ipv6): ein zusätzliches Netz mit IPv6 für CON10ER.
#
# Docker veröffentlicht die Ports auch auf IPv6. Ohne eigene IPv6-Adresse sähe CON10ER alle
# IPv6-Besucher nur mit der Adresse des Docker-Netzes. Das Standardnetz bleibt unverändert, damit
# andere Container, die daran hängen, nichts merken. Rückgängig: install.sh --update --no-ipv6.
services:
  con10er:
    networks:
      default: {}
      ipv6: {}

networks:
  ipv6:
    enable_ipv6: true
EOF
	asroot cp "$TMP_DIR/compose.ipv6.yaml" "$INSTALL_DIR/compose.ipv6.yaml"
	asroot chmod 644 "$INSTALL_DIR/compose.ipv6.yaml"
}

# apply_ipv6 brings the IPv6 network of an existing installation in line before docker compose up. Only
# --ipv6 and --no-ipv6 change something: with an IPv6 address CON10ER also finds the public IPv6 address
# of the server and names it in DNS records, which is for the operator to decide.
apply_ipv6() {
	files=$(env_get COMPOSE_FILE)
	case ":$files:" in
	*:compose.ipv6.yaml:*)
		if [ "$OPT_IPV6" = 0 ]; then
			files=$(printf '%s\n' ":$files:" | sed -e 's/:compose\.ipv6\.yaml:/:/' -e 's/^://' -e 's/:$//')
			env_set COMPOSE_FILE "$files"
			env_set CON10ER_IPV6 off
			say "    Eigenes Netz mit IPv6 abgeschaltet."
		fi
		return 0
		;;
	esac
	if [ "$OPT_IPV6" = 0 ]; then
		env_set CON10ER_IPV6 off
		return 0
	fi
	if [ "$OPT_IPV6" != 1 ]; then
		[ "$(env_get CON10ER_IPV6)" != off ] || return 0
		if ipv6_available; then
			say "    Hinweis: CON10ER sieht IPv6-Besucher nur mit der Adresse des Docker-Netzes. Beheben (CON10ER startet dabei neu): $(script_hint --update --ipv6)"
		fi
		return 0
	fi
	if ! ipv6_available; then
		warn "Kein eigenes Netz mit IPv6: $IPV6_WHY. Sonst läuft alles weiter wie bisher."
		return 0
	fi
	if [ -z "$files" ]; then
		# With COMPOSE_FILE docker compose no longer finds its files by itself.
		for f in compose.yaml compose.yml docker-compose.yml docker-compose.yaml; do
			if asroot test -f "$INSTALL_DIR/$f"; then
				files="$f"
				break
			fi
		done
		for f in compose.override.yaml compose.override.yml docker-compose.override.yml docker-compose.override.yaml; do
			if asroot test -f "$INSTALL_DIR/$f"; then
				files="$files:$f"
				break
			fi
		done
	fi
	write_ipv6_file
	asroot cp -p "$ENV_FILE" "$TMP_DIR/env.before"
	env_set COMPOSE_FILE "$files:compose.ipv6.yaml"
	if ! compose config -q >/dev/null 2>&1; then
		asroot cp "$TMP_DIR/env.before" "$ENV_FILE"
		warn "Kein eigenes Netz mit IPv6: compose.ipv6.yaml passt nicht zu deiner Compose-Datei. Sonst läuft alles weiter wie bisher."
		return 0
	fi
	[ -z "$(env_get CON10ER_IPV6)" ] || env_set CON10ER_IPV6 on
	say "    CON10ER bekommt zusätzlich ein eigenes Netz mit IPv6 (compose.ipv6.yaml); bestehende Netze bleiben unverändert."
}

# --- start and health -------------------------------------------------------------------------

start_and_wait() {
	step "Lade das Image (docker compose pull)"
	compose pull
	step "Starte CON10ER (docker compose up -d)"
	compose up -d
	step "Warte, bis CON10ER bereit ist"
	i=0
	while [ "$i" -lt 90 ]; do
		if dk exec "$CONTAINER" /usr/local/bin/con10er-server -healthcheck >/dev/null 2>&1; then
			say "    CON10ER ist bereit."
			return 0
		fi
		state=$(dk inspect --format '{{.State.Status}}' "$CONTAINER" 2>/dev/null || true)
		case "$state" in
		exited | dead)
			dk logs --tail 30 "$CONTAINER" >&2 2>&1 || true
			die "Der Container $CONTAINER ist beendet. Log oben; danach: cd $INSTALL_DIR && docker compose logs"
			;;
		esac
		i=$((i + 1))
		sleep 2
	done
	dk logs --tail 30 "$CONTAINER" >&2 2>&1 || true
	die "CON10ER wurde nicht innerhalb von 3 Minuten bereit. Log: cd $INSTALL_DIR && docker compose logs"
}

running_version() {
	dk exec "$CONTAINER" /usr/local/bin/con10er-server -version 2>/dev/null | awk 'NR == 1 { print $2 }'
}

# local_host prints the address under which this host reaches the web interface for a CON10ER_BIND.
local_host() {
	case "$1" in
	'' | 0.0.0.0) say 127.0.0.1 ;;
	'[::]') say '[::1]' ;;
	*) say "$1" ;;
	esac
}

# setup_required asks the local server whether the first administrator still has to be created
# (plain HTTP on this host, no download). A redirect means HTTPS is switched on, which only an
# administrator can do. Unknown counts as required.
setup_required() { # bind port
	url="http://$(local_host "$1"):$2/api/v1/auth/status"
	if have curl; then
		status=$(curl -sS --max-time 5 --noproxy '*' -w '\n%{http_code}' "$url" 2>/dev/null) || status=""
		case "$(printf '%s\n' "$status" | tail -n 1)" in
		30[1278]) return 1 ;;
		esac
	elif have wget; then
		status=$(wget -q -T 5 --no-proxy -O - "$url" 2>/dev/null) || status=""
	else
		status=""
	fi
	case "$status" in
	*'"setupRequired":false'*) return 1 ;;
	esac
	return 0
}

# public_answers asks whether CON10ER already answers at its public address (CON10ER_PUBLIC_URL), first
# through the ports of CON10ER Edge on this host (it needs a moment after a restart), then the way a
# browser takes. Without curl it trusts the setting once the first administrator exists.
public_answers() { # url edge bind port
	if ! have curl; then
		if setup_required "$3" "$4"; then return 1; fi
		return 0
	fi
	hostport=${1#*://}
	hostport=${hostport%%/*}
	if [ "$2" = 1 ]; then
		name=${hostport%%:*}
		i=0
		while [ "$i" -lt 8 ]; do
			status=$(curl -sk --max-time 5 --noproxy '*' --resolve "$name:$EDGE_HTTPS_PORT:127.0.0.1" \
				"https://$name:$EDGE_HTTPS_PORT/api/v1/auth/status" 2>/dev/null) || status=""
			case "$status" in *'"setupRequired"'*) return 0 ;; esac
			i=$((i + 1))
			sleep 1
		done
	fi
	status=$(curl -sk --max-time 5 "${1%%://*}://$hostport/api/v1/auth/status" 2>/dev/null) || status=""
	case "$status" in *'"setupRequired"'*) return 0 ;; esac
	return 1
}

# script_hint prints how to call this script again for the installation directory.
script_hint() {
	if [ "$INSTALL_DIR" = "$DEFAULT_DIR" ]; then
		say "curl -fsSL https://con10er.com/install.sh | sh -s -- $*"
	else
		say "curl -fsSL https://con10er.com/install.sh | sh -s -- --dir $INSTALL_DIR $*"
	fi
}

print_access() { # port domain edge bind [public-url]
	port="$1"
	domain="$2"
	edge="${3:-0}"
	bind="${4:-}"
	kind=$(bind_kind "$bind")
	public=""
	if [ -n "${5:-}" ] && public_answers "$5" "$edge" "$bind" "$port"; then public="${5%/}"; fi
	say ""
	say "CON10ER läuft."
	[ -z "$public" ] || say "  Weboberfläche: $public"
	case "$kind${public:+-too}" in
	local-too) say "  Ohne HTTPS nur auf diesem Server: http://$bind:$port" ;;
	public-too) say "  Ohne HTTPS auch unter: http://$(host_address):$port" ;;
	address-too) say "  Ohne HTTPS auch unter: http://$bind:$port" ;;
	local)
		ssh_user="${SUDO_USER:-$(id -un 2>/dev/null || true)}"
		[ -n "$ssh_user" ] || ssh_user="<benutzer>"
		say "  Weboberfläche: nur auf diesem Server ($bind:$port), nicht aus dem Netz erreichbar."
		say "  Von deinem Rechner aus per SSH-Tunnel:"
		say "    ssh -L $port:$bind:$port $ssh_user@$(host_address)"
		say "  und dann im Browser: http://localhost:$port"
		;;
	public) say "  Weboberfläche: http://$(host_address):$port (HTTP, unverschlüsselt)" ;;
	*) say "  Weboberfläche: http://$bind:$port (HTTP, unverschlüsselt)" ;;
	esac
	if [ -n "${5:-}" ]; then
		[ -n "$public" ] || say "  Öffentliche Adresse laut .env: $5 (antwortet gerade nicht)"
	elif [ -n "$domain" ] && [ "$edge" = 0 ]; then
		say "  Später unter:  https://$domain (Reverse-Proxy mit TLS oder HTTPS unter Einstellungen › Server & TLS)"
	fi
	if [ "$edge" = 1 ]; then
		say ""
		say "CON10ER Edge: Die Ports $EDGE_HTTP_PORT (HTTP) und $EDGE_HTTPS_PORT (HTTPS) zeigen auf CON10ER."
	fi
	if [ "$edge" = 1 ] && [ -z "$public" ]; then
		say "  Solange HTTPS aus ist, lauscht CON10ER nur auf Port $port (HTTP); $EDGE_HTTP_PORT und $EDGE_HTTPS_PORT antworten erst danach."
		say "  Einrichtung in der Weboberfläche (falls noch nicht geschehen):"
		if [ -n "$domain" ]; then
			say "    1. Einstellungen › Server & TLS: HTTPS für $domain einschalten (z. B. Let’s Encrypt; Port 443 ist vorbelegt)."
		else
			say "    1. Einstellungen › Server & TLS: HTTPS für deine Domain einschalten (z. B. Let’s Encrypt; Port 443 ist vorbelegt)."
		fi
		say "    2. Domains › Eingang auf CON10ER Edge stellen, damit Edge die Routen deiner Projekte bedient."
		say "  Vorher die Domain per A-/AAAA-Eintrag auf diesen Server zeigen lassen und $EDGE_HTTP_PORT und $EDGE_HTTPS_PORT in der Firewall freigeben."
		say "  Das HTTPS des Servers teilt sich die Ports mit Edge.${domain:+ Danach erreichst du CON10ER unter https://$domain.}"
	fi
	if [ "$edge" = 1 ] && [ "$kind" = public ]; then
		warn "Die Weboberfläche ist auf Port $port von überall erreichbar, unverschlüsselt (HTTP): Anmeldedaten gehen im Klartext über das Netz. Docker veröffentlicht den Port an der Firewall des Hosts vorbei."
		warn "Nur lokal veröffentlichen (Zugriff dann per SSH-Tunnel bzw. über HTTPS auf $EDGE_HTTPS_PORT): $(script_hint --update --local)"
	fi
	if setup_required "$bind" "$port"; then
		token=$(dk logs "$CONTAINER" 2>&1 | sed -n 's/.*"setup_token":"\([^"]*\)".*/\1/p' | tail -n 1)
		say ""
		say "Ersteinrichtung: Öffne die Weboberfläche und lege deinen Admin an."
		if [ -t 1 ] && [ -n "$token" ]; then
			say "  Setup-Token (einmalig, gilt bis zum ersten Konto): $token"
		else
			say "  Setup-Token anzeigen: docker logs $CONTAINER 2>&1 | grep setup_token"
		fi
		say "  Stell CON10ER bis dahin nicht ungeschützt ins Internet."
	fi
	say ""
	say "Installationsverzeichnis: $INSTALL_DIR"
	say "  .env enthält den Hauptschlüssel (CON10ER_SECRET_KEY): sichere sie zusammen mit den Daten und gib sie nicht weiter."
	say "  Aktualisieren: dieses Skript erneut ausführen (oder mit --update)."
}

# --- fresh installation -----------------------------------------------------------------------

install_fresh() {
	CONTAINER="${CON10ER_CONTAINER_NAME:-con10er}"
	if dk ps -a --format '{{.Names}}' | grep -qx "$CONTAINER"; then
		die "Es gibt schon einen Container $CONTAINER, aber keine Installation in $INSTALL_DIR. Gib mit --dir das Verzeichnis der bestehenden Installation an."
	fi

	resolve_tag
	download_release

	port="${OPT_PORT:-$DEFAULT_PORT}"
	domain="$OPT_DOMAIN"
	edge="$OPT_EDGE"
	if [ "$OPT_YES" = 0 ]; then
		[ "$TTY" = 1 ] || die "Keine Rückfrage möglich (kein Terminal). Mit --yes und Optionen installieren, z. B.: curl -fsSL https://con10er.com/install.sh | sh -s -- --yes"
		say ""
		while :; do
			ask "Port der Weboberfläche" "$port"
			port="$REPLY"
			valid_port "$port" && ! port_in_use "$port" && break
			say "    Port $port ist ungültig oder schon belegt."
		done
		while :; do
			ask "Domain (optional, leer lassen für Zugriff über die IP-Adresse)" "$domain"
			domain="$REPLY"
			{ [ -z "$domain" ] || valid_domain "$domain"; } && break
			say "    Ungültige Domain: $domain"
			domain=""
		done
		if [ "$edge" = 0 ] && confirm "Ports 80 und 443 für CON10ER Edge und das HTTPS des Servers freigeben?" n; then
			edge=1
		fi
		if [ "$OPT_BIND_SET" = 0 ]; then
			if [ "$edge" = 1 ] || [ -n "$domain" ]; then
				local_default=j
			else
				local_default=n
			fi
			OPT_BIND_SET=1
			OPT_BIND=""
			if confirm "Weboberfläche (Port $port, HTTP) nur auf diesem Server veröffentlichen (127.0.0.1, Zugriff per SSH-Tunnel)?" "$local_default"; then
				OPT_BIND=127.0.0.1
			fi
		fi
	fi
	valid_port "$port" || die "Ungültiger Port: $port"
	if [ -n "$domain" ]; then
		valid_domain "$domain" || die "Ungültige Domain: $domain"
	fi
	if port_in_use "$port"; then
		die "Port $port ist schon belegt. Wähle einen anderen mit --port."
	fi
	if [ "$edge" = 1 ]; then
		if ! valid_port "$EDGE_HTTP_PORT" || ! valid_port "$EDGE_HTTPS_PORT" || [ "$EDGE_HTTP_PORT" = "$EDGE_HTTPS_PORT" ]; then
			die "Ungültige Edge-Ports: CON10ER_EDGE_HTTP_PORT=$EDGE_HTTP_PORT, CON10ER_EDGE_HTTPS_PORT=$EDGE_HTTPS_PORT"
		fi
		if [ "$EDGE_HTTP_PORT" = "$port" ] || [ "$EDGE_HTTPS_PORT" = "$port" ]; then
			die "Port $port ist schon für CON10ER Edge vorgesehen. Wähle mit --port einen anderen Port für die Weboberfläche."
		fi
		busy=""
		for p in "$EDGE_HTTP_PORT" "$EDGE_HTTPS_PORT"; do
			if port_in_use "$p"; then busy="$busy $p"; fi
		done
		if [ -n "$busy" ]; then
			warn "Port(s)${busy} sind belegt (läuft schon ein Webserver oder Reverse-Proxy?). CON10ER Edge wird nicht aktiviert; gib die Ports frei und richte es später ein."
			edge=0
		fi
	fi
	# The web interface speaks plain HTTP until HTTPS is switched on in the interface: with a domain or
	# Edge (a server on the Internet) it stays on the loopback address unless --bind says otherwise.
	if [ "$OPT_BIND_SET" = 1 ]; then
		bind="$OPT_BIND"
	elif [ "$edge" = 1 ] || [ -n "$domain" ]; then
		bind=127.0.0.1
	else
		bind=""
	fi

	data_dir="$INSTALL_DIR/data"
	if asroot test -e "$data_dir/con10er.db" || asroot test -e "$data_dir/secret.key"; then
		die "$data_dir enthält schon Daten, aber $ENV_FILE fehlt. Stelle die .env aus deiner Sicherung wieder her; das Skript legt keinen neuen Schlüssel über bestehende Daten."
	fi
	sock=/var/run/docker.sock
	[ -S "$sock" ] || die "$sock fehlt. Das Skript unterstützt Docker mit dem Standard-Socket (Rootless Docker: Installation von Hand, siehe $DOCS_URL)."
	gid=$(stat -c %g "$sock")

	say ""
	say "Installation:"
	say "  Version:      ${TAG#v}"
	say "  Verzeichnis:  $INSTALL_DIR (Daten in $data_dir)"
	say "  Port:         $port ($(bind_label "$bind"))"
	[ -z "$domain" ] || say "  Domain:       $domain"
	[ "$edge" = 0 ] || say "  Edge:         Ports $EDGE_HTTP_PORT/$EDGE_HTTPS_PORT für CON10ER Edge und das HTTPS des Servers"
	if [ "$OPT_YES" = 0 ]; then
		confirm "Jetzt installieren?" j || die "Abgebrochen, nichts wurde geändert."
	fi

	step "Lege $INSTALL_DIR an"
	asroot mkdir -p "$INSTALL_DIR" 2>/dev/null ||
		die "$INSTALL_DIR kann nicht angelegt werden. Als root bzw. mit sudo ausführen oder mit --dir ein beschreibbares Verzeichnis wählen."
	asroot mkdir -p "$data_dir"
	if [ "$(id -u)" = 0 ] || [ "$USE_SUDO" = 1 ]; then
		asroot chown "$DATA_UID:$DATA_UID" "$data_dir"
		data_ref="$data_dir"
	else
		# Without root the directory cannot belong to the container user: use a Docker volume.
		asroot rmdir "$data_dir" 2>/dev/null || true
		data_ref="con10er_data"
		warn "Ohne root-Rechte liegen die Daten im Docker-Volume con10er_data statt in $data_dir."
	fi
	[ ! -d "$data_dir" ] || asroot chmod 700 "$data_dir"

	asroot cp "$TMP_DIR/compose.yaml" "$INSTALL_DIR/compose.yaml"
	asroot chmod 644 "$INSTALL_DIR/compose.yaml"
	if [ "$edge" = 1 ]; then
		cat >"$TMP_DIR/compose.edge.yaml" <<'EOF'
# Angelegt von install.sh (--edge): CON10ER Edge und das HTTPS des Servers auf den Ports 80 und 443.
#
# Edge lauscht im Container auf :80 und :443 (CON10ER_EDGE_HTTP_ADDR/_HTTPS_ADDR), der Host
# veröffentlicht CON10ER_EDGE_HTTP_PORT/_HTTPS_PORT aus der .env (Standard 80 und 443) dorthin.
# Das HTTPS des Servers (Einstellungen › Server & TLS) ist mit denselben Ports vorbelegt
# (CON10ER_TLS_PORT/_HTTP_PORT) und teilt sie mit Edge: Edge beantwortet die Hostnamen seiner
# Routen, die Namen von CON10ER an den Server selbst. Den Eingang stellst du unter Domains › Eingang
# auf CON10ER Edge.
#
# Der Container läuft weiter als Benutzer 65532 ohne Capabilities: Ports unter 1024 im eigenen
# Netz-Namespace erlaubt die Einstellung unten (bei Docker ohnehin Standard).
services:
  con10er:
    ports:
      - "${CON10ER_EDGE_HTTP_PORT:-80}:80"
      - "${CON10ER_EDGE_HTTPS_PORT:-443}:443"
    sysctls:
      net.ipv4.ip_unprivileged_port_start: "0"
    environment:
      CON10ER_EDGE_HTTP_ADDR: ":80"
      CON10ER_EDGE_HTTPS_ADDR: ":443"
      CON10ER_TLS_PORT: "443"
      CON10ER_TLS_HTTP_PORT: "80"
EOF
		asroot cp "$TMP_DIR/compose.edge.yaml" "$INSTALL_DIR/compose.edge.yaml"
		asroot chmod 644 "$INSTALL_DIR/compose.edge.yaml"
	fi

	ipv6=0
	if [ "$OPT_IPV6" != 0 ]; then
		if ipv6_available; then
			ipv6=1
			write_ipv6_file
			say "    Eigenes Netz mit IPv6: CON10ER sieht auch IPv6-Besucher mit ihrer Adresse."
		elif [ "$OPT_IPV6" = 1 ]; then
			warn "Kein eigenes Netz mit IPv6: $IPV6_WHY."
		fi
	fi
	compose_files="compose.yaml"
	[ "$edge" = 0 ] || compose_files="$compose_files:compose.edge.yaml"
	[ "$ipv6" = 0 ] || compose_files="$compose_files:compose.ipv6.yaml"

	public_url=""
	[ -z "$domain" ] || public_url="https://$domain"
	secret=$(new_secret)
	[ -n "$secret" ] || die "Der Hauptschlüssel konnte nicht erzeugt werden."
	{
		say "# CON10ER – angelegt von install.sh am $(date -u +%Y-%m-%dT%H:%M:%SZ)."
		say "# Enthält den Hauptschlüssel: zusammen mit den Daten sichern, nicht weitergeben."
		say "# install.sh überschreibt diese Datei nie; beim Update ändert es nur einzelne Zeilen (CON10ER_VERSION, mit --bind/--local CON10ER_BIND, für IPv6 COMPOSE_FILE)."
		say "CON10ER_VERSION=${TAG#v}"
		say "# CON10ER_BIND: Host-Adresse der Weboberfläche (leer = alle Adressen, 127.0.0.1 = nur dieser Server)."
		say "CON10ER_BIND=$bind"
		say "CON10ER_PORT=$port"
		say "CON10ER_DATA=$data_ref"
		say "CON10ER_PUBLIC_URL=$public_url"
		say "DOCKER_GID=$gid"
		[ "$CONTAINER" = con10er ] || say "CON10ER_CONTAINER_NAME=$CONTAINER"
		[ "$compose_files" = compose.yaml ] || say "COMPOSE_FILE=$compose_files"
		[ "$OPT_IPV6" != 0 ] || say "CON10ER_IPV6=off"
		if [ "$edge" = 1 ]; then
			say "CON10ER_EDGE_HTTP_PORT=$EDGE_HTTP_PORT"
			say "CON10ER_EDGE_HTTPS_PORT=$EDGE_HTTPS_PORT"
		fi
		say "CON10ER_COMPOSE_SHA256=$(sha256_of "$TMP_DIR/compose.yaml")"
		say "CON10ER_SECRET_KEY=$secret"
	} >"$TMP_DIR/env"
	secret=""
	# Never overwrite an existing .env (a second run would have taken the update path).
	if asroot test -e "$ENV_FILE"; then
		die "$ENV_FILE existiert schon; sie wird nicht überschrieben."
	fi
	asroot cp "$TMP_DIR/env" "$ENV_FILE"
	asroot chmod 600 "$ENV_FILE"
	say "    .env mit neuem Hauptschlüssel angelegt (Rechte 600)."

	start_and_wait
	print_access "$port" "$domain" "$edge" "$bind"
}

# --- update -----------------------------------------------------------------------------------

update_existing() {
	CONTAINER=$(env_get CON10ER_CONTAINER_NAME)
	[ -n "$CONTAINER" ] || CONTAINER="${CON10ER_CONTAINER_NAME:-con10er}"
	port_raw=$(env_get CON10ER_PORT)
	split_port_value "$port_raw"
	port="$SP_PORT"
	[ -n "$port" ] || port="$DEFAULT_PORT"
	if asroot grep -q '^CON10ER_BIND=' "$ENV_FILE"; then
		bind=$(env_get CON10ER_BIND)
		[ -z "$SP_ADDR" ] || [ -n "$bind" ] || bind="$SP_ADDR"
	else
		bind="$SP_ADDR"
	fi
	public_url=$(env_get CON10ER_PUBLIC_URL)
	domain=${public_url#https://}
	domain=${domain#http://}
	domain=${domain%%/*}
	edge=0
	case "$(env_get COMPOSE_FILE)" in
	*compose.edge.yaml*)
		edge=1
		v=$(env_get CON10ER_EDGE_HTTP_PORT)
		[ -z "$v" ] || EDGE_HTTP_PORT="$v"
		v=$(env_get CON10ER_EDGE_HTTPS_PORT)
		[ -z "$v" ] || EDGE_HTTPS_PORT="$v"
		;;
	esac

	say "Bestehende Installation in $INSTALL_DIR gefunden."
	if [ -n "$OPT_PORT$OPT_DOMAIN" ] || [ "$OPT_EDGE" = 1 ]; then
		warn "--port, --domain und --edge gelten nur für eine neue Installation; die bestehende .env bleibt dafür unverändert."
	fi

	env_version=$(env_get CON10ER_VERSION)
	current=$(running_version || true)
	if [ -z "$current" ]; then
		current="$env_version"
	elif [ -n "$env_version" ] && [ "$current" != "$env_version" ] &&
		printf '%s\n' "$current" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$'; then
		# Updated from the interface (self-update): keep docker compose from starting the old version again.
		env_set CON10ER_VERSION "$current"
		say "    CON10ER_VERSION in .env auf die laufende Version $current gesetzt (Update aus der Oberfläche)."
	fi
	resolve_tag
	target="${TAG#v}"
	say "  Installiert: ${current:-unbekannt}"
	say "  Verfügbar:   $target"

	if [ -n "$current" ] && printf '%s\n' "$current" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$'; then
		c=$(version_cmp "$target" "$current")
		if [ "$c" = 0 ]; then
			say "CON10ER ist aktuell."
			apply_bind
			apply_ipv6
			step "Stelle sicher, dass CON10ER läuft"
			compose up -d
			start_wait_only
			print_access "$port" "$domain" "$edge" "$bind" "$public_url"
			return 0
		fi
		if [ "$c" = -1 ]; then
			die "$target ist älter als die installierte Version $current. Ein Downgrade ist nicht möglich (Datenbank-Migrationen laufen nur vorwärts)."
		fi
	fi

	confirm "Auf $target aktualisieren? Daten und .env bleiben erhalten. Sichere vorher deine Daten (Handbuch › Betrieb › Sichern)." n ||
		die "Abgebrochen, nichts wurde geändert."

	download_release
	compose_file="$INSTALL_DIR/compose.yaml"
	recorded=$(env_get CON10ER_COMPOSE_SHA256)
	if asroot test -f "$compose_file" && [ -n "$recorded" ]; then
		asroot cat "$compose_file" >"$TMP_DIR/compose.current"
		if [ "$(sha256_of "$TMP_DIR/compose.current")" = "$recorded" ]; then
			asroot cp "$compose_file" "$compose_file.bak"
			asroot cp "$TMP_DIR/compose.yaml" "$compose_file"
			asroot chmod 644 "$compose_file"
			env_set CON10ER_COMPOSE_SHA256 "$(sha256_of "$TMP_DIR/compose.yaml")"
			say "    compose.yaml ersetzt (vorherige Fassung: compose.yaml.bak)."
		else
			warn "compose.yaml wurde von Hand geändert und bleibt unverändert; die neue Fassung liegt als compose.yaml.new daneben."
			asroot cp "$TMP_DIR/compose.yaml" "$compose_file.new"
			asroot chmod 644 "$compose_file.new"
		fi
	else
		say "    Eigene Compose-Datei erkannt: sie bleibt unverändert, nur CON10ER_VERSION in .env wird gesetzt."
	fi
	env_set CON10ER_VERSION "$target"
	apply_bind
	apply_ipv6

	start_and_wait
	now=$(running_version || true)
	if [ -n "$now" ] && [ "$now" != "$target" ]; then
		warn "Es läuft Version $now statt $target. Prüfe, ob deine Compose-Datei die Version fest einträgt (CON10ER_VERSION)."
	fi
	say ""
	say "CON10ER ist auf ${now:-$target} aktualisiert."
	print_access "$port" "$domain" "$edge" "$bind" "$public_url"
}

# apply_bind brings CON10ER_BIND/CON10ER_PORT of an existing installation in line, right before
# docker compose up. Only the two lines change (env_set keeps the rest and mode 600):
#   - with --bind/--local: the address the user asked for;
#   - otherwise CON10ER_PORT=ADDRESS:PORT (the workaround before CON10ER_BIND) is split into
#     CON10ER_BIND and CON10ER_PORT. The published address stays the same; nothing becomes public.
# A compose.yaml without CON10ER_BIND (own or modified file, or before 0.4.1) only understands the
# address in CON10ER_PORT, so there the address stays (or goes) in CON10ER_PORT.
apply_bind() {
	supports=0
	if asroot grep -q 'CON10ER_BIND' "$INSTALL_DIR/compose.yaml" 2>/dev/null; then
		supports=1
	fi
	if [ "$OPT_BIND_SET" = 1 ]; then
		bind="$OPT_BIND"
		if [ "$supports" = 1 ]; then
			env_set CON10ER_BIND "$bind"
			env_set CON10ER_PORT "$port"
		else
			env_set CON10ER_PORT "${bind:+$bind:}$port"
		fi
		say "    Weboberfläche auf Port $port: $(bind_label "$bind") (.env angepasst)."
		return 0
	fi
	if [ "$supports" = 1 ] && [ -n "$SP_ADDR" ]; then
		env_set CON10ER_BIND "$bind"
		env_set CON10ER_PORT "$port"
		say "    CON10ER_PORT=$port_raw in CON10ER_BIND=$bind und CON10ER_PORT=$port aufgeteilt; die Adresse bleibt gleich."
	fi
}

start_wait_only() {
	i=0
	while [ "$i" -lt 90 ]; do
		if dk exec "$CONTAINER" /usr/local/bin/con10er-server -healthcheck >/dev/null 2>&1; then
			say "    CON10ER ist bereit."
			return 0
		fi
		i=$((i + 1))
		sleep 2
	done
	die "CON10ER antwortet nicht. Log: cd $INSTALL_DIR && docker compose logs"
}

# --- main -------------------------------------------------------------------------------------

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--dir | --port | --bind | --domain | --version)
			[ $# -ge 2 ] || die "$1 braucht einen Wert."
			case "$1" in
			--dir) OPT_DIR="$2" ;;
			--port) OPT_PORT="$2" ;;
			--bind) OPT_BIND="$2" && OPT_BIND_SET=1 ;;
			--domain) OPT_DOMAIN="$2" ;;
			--version) OPT_VERSION="$2" ;;
			esac
			shift 2
			;;
		--dir=*) OPT_DIR="${1#*=}" && shift ;;
		--port=*) OPT_PORT="${1#*=}" && shift ;;
		--bind=*) OPT_BIND="${1#*=}" && OPT_BIND_SET=1 && shift ;;
		--local) OPT_BIND=127.0.0.1 && OPT_BIND_SET=1 && shift ;;
		--domain=*) OPT_DOMAIN="${1#*=}" && shift ;;
		--version=*) OPT_VERSION="${1#*=}" && shift ;;
		--edge) OPT_EDGE=1 && shift ;;
		--ipv6) OPT_IPV6=1 && shift ;;
		--no-ipv6) OPT_IPV6=0 && shift ;;
		--update) OPT_UPDATE=1 && shift ;;
		-y | --yes) OPT_YES=1 && shift ;;
		-h | --help)
			usage
			exit 0
			;;
		*) die "Unbekannte Option: $1 (Hilfe: --help)" ;;
		esac
	done
	if [ -n "$OPT_PORT" ]; then
		valid_port "$OPT_PORT" || die "Ungültiger Port: $OPT_PORT"
	fi
	if [ -n "$OPT_DOMAIN" ]; then
		valid_domain "$OPT_DOMAIN" || die "Ungültige Domain: $OPT_DOMAIN"
	fi
	if [ "$OPT_BIND_SET" = 1 ]; then
		b=$(normalize_bind "$OPT_BIND") ||
			die "Ungültige Adresse für --bind: $OPT_BIND (erwartet z. B. 127.0.0.1, 192.168.1.10, ::1 oder all)"
		OPT_BIND="$b"
	fi
	INSTALL_DIR="${OPT_DIR:-$DEFAULT_DIR}"
	case "$INSTALL_DIR" in
	/*) ;;
	*) die "--dir braucht einen absoluten Pfad." ;;
	esac
	case "$INSTALL_DIR" in
	*[!A-Za-z0-9._/-]*) die "--dir darf nur Buchstaben, Ziffern und . _ - / enthalten." ;;
	esac
	INSTALL_DIR="${INSTALL_DIR%/}"
	[ -n "$INSTALL_DIR" ] || die "--dir darf nicht / sein."
	ENV_FILE="$INSTALL_DIR/.env"
}

main() {
	parse_args "$@"
	umask 077
	TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/con10er-install.XXXXXX")
	trap 'rm -rf "$TMP_DIR"' EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	detect_tty

	say "CON10ER – Installation"
	check_system

	if asroot test -f "$ENV_FILE"; then
		update_existing
	elif [ "$OPT_UPDATE" = 1 ]; then
		die "In $INSTALL_DIR gibt es keine Installation (.env fehlt). Ohne --update installiert das Skript neu; ein anderes Verzeichnis gibst du mit --dir an."
	else
		install_fresh
	fi
}

main "$@"
