#!/bin/sh
# CON10ER – einen leeren Linux-Server als Host für CON10ER Cloud einrichten
#
#   Den fertigen Befehl zeigt CON10ER: Einstellungen › Server › Cloud-Hosts › Neuen Cloud-Host einrichten.
#
#   curl -fsSLO https://github.com/CallMeTechie/CON10ER/releases/latest/download/cloud-host.sh
#   CON10ER_ENROLL_TOKEN=c10e_… sh cloud-host.sh --server https://con10er.example.com --fingerprint …
#   sh cloud-host.sh --check
#
# Das Skript setzt um, was docs/cloud-hosts.md beschreibt: Docker, gVisor (runsc), /etc/docker/daemon.json,
# Firewall für Container, Grenzen für den Docker-Dienst, Agent. Es prüft den Server zuerst und bricht ab,
# bevor es etwas ändert. Ein zweiter Lauf ändert nichts, was schon stimmt. Die Regeln der Firewall gelten nur
# für die Netze von Docker (docker0, br-…), nie für deinen Zugang per SSH.
#
# Dateien, die es anlegt:
#   /etc/docker/daemon.json (ergänzt, vorher gesichert), /usr/local/lib/con10er-gvisor, /usr/local/bin/runsc,
#   /usr/local/sbin/con10er-cloud-firewall, /etc/systemd/system/con10er-cloud-firewall.service,
#   /etc/systemd/system/docker.service.d/con10er-cloud.conf, mit --swap /swapfile
set -eu

# Everything runs from main at the very end of the file: a download that breaks off in the middle
# (curl | sh) never executes half a script.

UI_PATH="Einstellungen › Server › Cloud-Hosts"
DOCS_URL="https://github.com/CallMeTechie/CON10ER/blob/main/docs/cloud-hosts.md"
DOCKER_REPO="https://download.docker.com/linux"
GVISOR_URL="https://storage.googleapis.com/gvisor/releases/release/latest"
AGENT_IMAGE="ghcr.io/callmetechie/con10er-agent:latest"
PROBE_IMAGE="busybox:1.37" # the helper image of CON10ER, the server uses it on this host as well
AGENT=con10er-agent
OWNER_LABEL="io.con10er.cloud.owner"
MIN_DOCKER_MAJOR=24
MIN_DISK_GB=5
WANT_DISK_GB=20
POOLS="10.200.0.0/14 10.100.0.0/14 10.40.0.0/14 172.24.0.0/14"
DENY_NETS="10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 100.64.0.0/10"

DAEMON_JSON=/etc/docker/daemon.json
RUNSC=/usr/local/bin/runsc
GVISOR_DIR=/usr/local/lib/con10er-gvisor
FIREWALL=/usr/local/sbin/con10er-cloud-firewall
FIREWALL_NAME=con10er-cloud-firewall.service
FIREWALL_UNIT=/etc/systemd/system/$FIREWALL_NAME
DROPIN=/etc/systemd/system/docker.service.d/con10er-cloud.conf
SWAPFILE=/swapfile

OPT_SERVER=""
OPT_FINGERPRINT=""
OPT_IMAGE=""
OPT_ALLOW=""
OPT_POOL=""
OPT_SWAP=""
OPT_CHECK=0
OPT_YES=0
OPT_UPDATE_GVISOR=0

TOKEN="${CON10ER_ENROLL_TOKEN:-}"
unset CON10ER_ENROLL_TOKEN # no other program needs it

TMP_DIR=""
TTY=0
HAVE_DOCKER=0
USERNS=0
SAVED_SERVER=""
NEED_DOCKER=0
NEED_SWAP=0
NEED_RUNSC=0
NEED_DAEMON=0
NEED_DROPIN=0
NEED_FIREWALL=0
NEED_UNIT=0
NEED_AGENT="" # start: the container exists; create: a new container
FAILED=0

say() { printf '%s\n' "$*"; }
step() { printf '==> %s\n' "$*"; }
warn() { printf 'Achtung: %s\n' "$*" >&2; }
die() {
	printf 'Fehler: %s\n' "$*" >&2
	exit 1
}
have() { command -v "$1" >/dev/null 2>&1; }

# The checks collect what they find; everything is shown at once before anything changes.
problem() { printf '  - %s\n' "$*" >>"$TMP_DIR/problems"; }
note() { printf '  - %s\n' "$*" >>"$TMP_DIR/notes"; }
plan() { printf '  - %s\n' "$*" >>"$TMP_DIR/plan"; }

usage() {
	cat <<'EOF'
Einen leeren Linux-Server als Host für CON10ER Cloud einrichten

Den fertigen Befehl mit Token zeigt CON10ER unter Einstellungen › Server › Cloud-Hosts ›
Neuen Cloud-Host einrichten. Als root ausführen.

Aufruf:
  sh cloud-host.sh --server URL --fingerprint FP [Optionen]
  sh cloud-host.sh --check

Optionen:
  --server URL       Adresse von CON10ER, mit der sich der Agent verbindet
  --fingerprint FP   CA-Fingerprint von CON10ER (steht im fertigen Befehl)
  --image IMAGE      Image des Agents (Standard: das neueste)
  --allow ADRESSE    Diese interne IPv4-Adresse (oder dieses Netz) darf der Docker-Dienst erreichen, z. B.
                     einen DNS-Server oder eine Registry; mehrfach möglich
  --pool NETZ        Adressbereich für die Netze der Kunden, /8 bis /16 (Standard: 10.200.0.0/14)
  --swap GB          Auslagerungsdatei /swapfile mit dieser Größe anlegen, falls es noch keinen Swap gibt
  --update-gvisor    gVisor auf die neueste Version bringen
  --check            Nur prüfen, nichts einrichten (startet dafür kurz einen Test-Container)
  -y, --yes          Ohne Rückfrage
  -h, --help         Diese Hilfe

Das Einmal-Token kommt in der Variable CON10ER_ENROLL_TOKEN, damit es in keiner Prozessliste steht.
Ein zweiter Lauf ändert nur, was noch fehlt. Exit-Code 0: alles in Ordnung, 1: Fehler oder offene Punkte.
EOF
}

# --- downloads (https only) -------------------------------------------------------------------

fetch() { # url file
	case "$1" in
	https://*) ;;
	*) die "Nur HTTPS-Downloads sind erlaubt: $1" ;;
	esac
	if have curl; then
		curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 --retry 3 --connect-timeout 20 -o "$2" "$1"
	elif have wget; then
		wget -q --https-only --tries=3 --timeout=20 -O "$2" "$1"
	else
		die "Weder curl noch wget gefunden. Bitte eins davon installieren."
	fi
}

# reachable says whether a web server answers at all; the status does not matter. The agent checks
# the identity of CON10ER with the fingerprint, nothing is sent here.
reachable() { # url
	if have curl; then
		curl -sk -o /dev/null --max-time 15 "$1" 2>/dev/null
	else
		status=0
		wget -q --no-check-certificate --tries=1 --timeout=15 -O /dev/null "$1" 2>/dev/null || status=$?
		[ "$status" = 0 ] || [ "$status" = 8 ] # 8: the server answered with an error
	fi
}

# --- interaction ------------------------------------------------------------------------------

detect_tty() {
	if (: </dev/tty) 2>/dev/null; then
		TTY=1
	fi
}

confirm() { # question -> exit status
	[ "$OPT_YES" = 0 ] || return 0
	[ "$TTY" = 1 ] || die "Keine Rückfrage möglich (kein Terminal). Mit --yes bestätigen."
	printf '%s [J/n]: ' "$1" >/dev/tty
	read -r answer </dev/tty || answer=n
	case "$answer" in
	'' | j | J | ja | Ja | y | Y | yes) return 0 ;;
	*) return 1 ;;
	esac
}

# --- addresses --------------------------------------------------------------------------------

valid_net() { # IPv4 address or network
	printf '%s\n' "$1" | awk -F'[./]' '
		!/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+(\/[0-9]+)?$/ { exit 1 }
		{ for (i = 1; i <= 4; i++) if ($i > 255) exit 1; if (NF == 5 && ($5 < 8 || $5 > 32)) exit 1 }'
}

# overlaps says whether an IPv4 address or network shares addresses with one of the others.
overlaps() { # net others...
	printf '%s\n' "$@" | awk -F'[./]' '
		{
			bits = (NF == 5) ? $5 : 32
			size = 2 ^ (32 - bits)
			from = int(($1 * 16777216 + $2 * 65536 + $3 * 256 + $4) / size) * size
			if (NR == 1) { a = from; b = from + size - 1; next }
			if (from <= b && from + size - 1 >= a) hit = 1
		}
		END { exit !hit }'
}

uplink() { ip -4 route show default 2>/dev/null | awk '{ for (i = 1; i < NF; i++) if ($i == "dev") { print $(i + 1); exit } }'; }

free_gb() { df -Pk "$1" | awk 'NR == 2 { print int($4 / 1048576) }'; }

# --- checks -----------------------------------------------------------------------------------

check_system() {
	[ "$(uname -s)" = Linux ] || die "Ein Cloud-Host braucht Linux."
	[ "$(id -u)" = 0 ] || die "Bitte als root ausführen: zuerst sudo -i, dann den Befehl noch einmal. Nichts wurde geändert."
	if [ ! -d /run/systemd/system ] || ! have systemctl; then
		die "Dieses System benutzt kein systemd. Nimm einen üblichen Server mit Debian oder Ubuntu."
	fi
	case "$(uname -m)" in
	x86_64 | aarch64) ;;
	*) die "Prozessor $(uname -m) wird nicht unterstützt (nur x86_64 und aarch64)." ;;
	esac
	have ip || die "Das Programm ip fehlt (Paket iproute2)."

	kernel=$(uname -r)
	if ! printf '%s\n' "$kernel" | awk -F'[.-]' '{ exit !($1 > 5 || ($1 == 5 && $2 >= 9)) }'; then
		problem "Der Linux-Kernel $kernel ist zu alt, gVisor braucht mindestens 5.9. Nimm ein neueres Betriebssystem."
	fi
	case "$(systemd-detect-virt --container 2>/dev/null || true)" in
	'' | none) ;;
	*) note "Der Server ist selbst ein Container (z. B. LXC). Das klappt oft nicht; besser ist eine echte virtuelle Maschine." ;;
	esac
	if [ ! -e /proc/net/if_inet6 ]; then
		note "IPv6 ist im Kernel abgeschaltet. Manche Apps starten so nicht (BookStack, Paperless-ngx), siehe $DOCS_URL"
	fi
	dir=/var/lib/docker
	[ -d "$dir" ] || dir=/var/lib
	free=$(free_gb "$dir")
	if [ "$free" -lt "$MIN_DISK_GB" ]; then
		problem "Unter $dir sind nur $free GB frei, nötig sind mindestens $MIN_DISK_GB GB."
	elif [ "$free" -lt "$WANT_DISK_GB" ]; then
		note "Unter $dir sind nur $free GB frei. Für Stacks von Kunden solltest du mehr einplanen."
	fi

	out=$(uplink)
	case "$out" in
	'') problem "Der Server hat keine IPv4-Standardroute, also keinen Weg ins Internet über IPv4." ;;
	docker0 | br-*)
		problem "Die Netzkarte ins Internet heißt $out, wie ein Netz von Docker. Die Firewall würde dich aussperren. Benenne sie um."
		;;
	esac
}

check_server_here() {
	found=0
	[ ! -e /opt/con10er/.env ] || found=1
	for f in /proc/[0-9]*/comm; do
		if [ "$(cat "$f" 2>/dev/null || true)" = con10er-server ]; then found=1; fi
	done
	if [ "$HAVE_DOCKER" = 1 ] && [ -n "$(docker ps -aq --filter label=io.con10er.role=server </dev/null)" ]; then found=1; fi
	[ "$found" = 0 ] || die "Auf diesem Server läuft CON10ER selbst. Er darf kein Cloud-Host sein; nimm einen eigenen, leeren Server. Nichts wurde geändert."
}

# docker_on_tcp: a port of the Docker API is open, or Docker is set up for one.
docker_on_tcp() {
	if grep -qE '^ *[0-9]+: [0-9A-F]+:(0947|0948) [0-9A-F]+:0000 0A' /proc/net/tcp /proc/net/tcp6 2>/dev/null; then
		return 0
	fi
	if grep -qs 'tcp://' "$DAEMON_JSON"; then
		return 0
	fi
	for f in /proc/[0-9]*/comm; do
		[ "$(cat "$f" 2>/dev/null || true)" = dockerd ] || continue
		if tr '\0' ' ' <"${f%comm}cmdline" 2>/dev/null | grep -q 'tcp://'; then return 0; fi
	done
	return 1
}

check_docker() {
	if docker_on_tcp; then
		problem "Docker ist über das Netz erreichbar (tcp://, Port 2375/2376). Schalte das ab (hosts in $DAEMON_JSON oder -H in der systemd-Unit)."
	fi

	if ! have docker; then
		NEED_DOCKER=1
		for f in /var/lib/docker/volumes/*/_data; do
			[ -e "$f" ] || continue
			problem "In /var/lib/docker liegen Volumes einer früheren Docker-Installation. Nimm einen leeren Server."
			break
		done
		check_docker_repo
		return 0
	fi
	case "$(command -v docker)" in
	/snap/*)
		problem "Docker ist als Snap installiert. Entferne es (snap remove docker), das Skript installiert dann das richtige Paket."
		return 0
		;;
	esac
	if docker --version 2>/dev/null </dev/null | grep -qi podman; then
		problem "Statt Docker ist Podman installiert (podman-docker). Entferne es, ein Cloud-Host braucht Docker."
		return 0
	fi
	if ! docker info >/dev/null 2>&1 </dev/null; then
		problem "Docker ist installiert, läuft aber nicht. Starte es mit: systemctl start docker"
		return 0
	fi
	if ! systemctl cat docker.service >/dev/null 2>&1; then
		problem "Docker läuft nicht als systemd-Dienst docker.service."
		return 0
	fi
	HAVE_DOCKER=1

	engine=$(docker version --format '{{.Server.Version}}' </dev/null 2>/dev/null || true)
	major=${engine%%.*}
	case "$major" in
	'' | *[!0-9]*) ;;
	*) [ "$major" -ge "$MIN_DOCKER_MAJOR" ] || problem "Docker $engine ist zu alt, nötig ist mindestens $MIN_DOCKER_MAJOR." ;;
	esac
	case "$(docker info --format '{{.Swarm.LocalNodeState}}' </dev/null)" in
	'' | inactive) ;;
	*) problem "Der Server gehört zu einem Docker Swarm. Verlasse ihn zuerst (docker swarm leave)." ;;
	esac
	security=$(docker info --format '{{.SecurityOptions}}' </dev/null)
	case "$security" in *name=rootless*) problem "Docker läuft ohne root-Rechte (rootless). Ein Cloud-Host braucht den normalen Dienst." ;; esac
	case "$security" in *name=userns*) USERNS=1 ;; esac

	# Whatever belongs to a customer carries a label, so a second run on a busy cloud host passes.
	docker ps -a --format "{{.Names}}|{{.Label \"$OWNER_LABEL\"}}|{{.Label \"io.con10er.helper\"}}" </dev/null >"$TMP_DIR/containers"
	docker volume ls --format "{{.Name}}|{{.Label \"$OWNER_LABEL\"}}|{{.Label \"io.con10er.helper.volume\"}}" </dev/null >"$TMP_DIR/volumes"
	customers=$(awk -F'|' '$2 != "" { print "yes"; exit }' "$TMP_DIR/containers" "$TMP_DIR/volumes")
	names=$(awk -F'|' -v a="$AGENT" '$1 != a && $2 == "" && $3 == "" { print $1 }' "$TMP_DIR/containers" | head -n 5 | paste -sd ' ' -)
	[ -z "$names" ] || problem "Hier gibt es schon andere Container ($names). Ein Cloud-Host darf nur für diesen Zweck da sein; entferne sie oder nimm einen leeren Server."
	names=$(awk -F'|' -v a="$AGENT" -v c="$customers" '
		$1 == a || $2 != "" || $3 != "" { next }
		c != "" && $1 ~ /^[0-9a-f]+$/ && length($1) == 64 { next } # anonymous volume of a customer
		{ print $1 }' "$TMP_DIR/volumes" | head -n 5 | paste -sd ' ' -)
	[ -z "$names" ] || problem "Hier gibt es schon andere Volumes ($names). Entferne sie oder nimm einen leeren Server."

	docker network ls --no-trunc --filter driver=bridge --format '{{.ID}}' </dev/null | cut -c1-12 >"$TMP_DIR/bridges"
	for i in /sys/class/net/br-*; do
		[ -e "$i" ] || continue
		i=${i##*/}
		grep -qx "${i#br-}" "$TMP_DIR/bridges" ||
			problem "Die Netzkarte $i heißt wie ein Netz von Docker, gehört aber nicht dazu. Die Firewall würde sie sperren. Benenne sie um."
	done
}

os_release() { sed -n "s/^$1=//p" /etc/os-release 2>/dev/null | tr -d "\"'" | head -n 1; }

# check_docker_repo makes sure that Docker can be installed before anything changes.
check_docker_repo() {
	OS_ID=$(os_release ID)
	OS_CODENAME=$(os_release VERSION_CODENAME)
	case "$OS_ID" in
	debian | ubuntu) ;;
	*)
		problem "Docker fehlt, und das Skript installiert es nur unter Debian und Ubuntu (hier: ${OS_ID:-unbekannt}). Installiere Docker nach https://docs.docker.com/engine/install/ und starte das Skript erneut."
		return 0
		;;
	esac
	if ! fetch "$DOCKER_REPO/$OS_ID/dists/$OS_CODENAME/Release" "$TMP_DIR/docker-release" 2>/dev/null; then
		problem "Die Paketquelle von Docker für $OS_ID $OS_CODENAME ist nicht erreichbar oder kennt diese Version nicht ($DOCKER_REPO)."
	fi
}

# check_dns: Docker loads images itself. If the DNS server of the host is in one of the networks the
# Docker service may no longer reach, no image could be loaded any more. A resolver on this host
# (127.0.0.53) asks for itself and is not affected.
check_dns() {
	ALLOW="$OPT_ALLOW"
	for a in $(sed -n 's/^IPAddressAllow=//p' "$DROPIN" 2>/dev/null || true); do
		ALLOW="$ALLOW $a"
	done
	ALLOW=$(printf '%s\n' "$ALLOW" | tr -s ' ' '\n' | sed '/^$/d' | sort -u | paste -sd ' ' -)
	for a in $ALLOW; do
		if overlaps "$a" 169.254.169.254; then
			problem "--allow $a gäbe Kunden einen Weg zu den Metadaten deines Anbieters (169.254.169.254). Das geht nicht."
		fi
	done
	awk '$1 == "nameserver" { print $2 }' /etc/resolv.conf >"$TMP_DIR/nameservers" 2>/dev/null || true
	while read -r ns; do
		valid_net "$ns" || continue # IPv6 is not limited
		# shellcheck disable=SC2086 # list of networks
		overlaps "$ns" $DENY_NETS || continue
		# shellcheck disable=SC2086 # list of addresses
		if [ -n "$ALLOW" ] && overlaps "$ns" $ALLOW; then continue; fi
		if overlaps "$ns" 169.254.0.0/16; then
			problem "Der DNS-Server $ns dieses Servers liegt im Bereich der Metadaten deines Anbieters. Trage in /etc/resolv.conf bzw. bei systemd-resolved einen öffentlichen ein, z. B. 9.9.9.9."
		else
			problem "Der DNS-Server $ns dieses Servers liegt in einem internen Netz, das der Docker-Dienst künftig nicht mehr erreicht. Trage einen öffentlichen ein (z. B. 9.9.9.9), oder erlaube ihn mit --allow $ns."
		fi
	done <"$TMP_DIR/nameservers"
}

check_swap() {
	[ -n "$OPT_SWAP" ] || return 0
	if awk 'NR > 1 { found = 1 } END { exit !found }' /proc/swaps; then
		note "Es gibt schon Swap, --swap ändert daran nichts."
	elif [ -e "$SWAPFILE" ]; then
		problem "$SWAPFILE gibt es schon, sie ist aber nicht in Benutzung. Aktiviere oder lösche sie."
	elif [ "$(free_gb /)" -lt $((OPT_SWAP + MIN_DISK_GB)) ]; then
		problem "Für $OPT_SWAP GB Swap ist nicht genug Speicherplatz frei."
	else
		NEED_SWAP=1
		plan "Swap: $SWAPFILE mit $OPT_SWAP GB"
	fi
}

check_runsc() {
	if ! "$RUNSC" --version >/dev/null 2>&1 </dev/null; then
		if [ -e "$RUNSC" ]; then
			problem "$RUNSC ist vorhanden, startet aber nicht. Lösche die Datei, dann installiert das Skript sie neu."
			return 0
		fi
		NEED_RUNSC=1
	elif [ "$OPT_UPDATE_GVISOR" = 1 ]; then
		NEED_RUNSC=1
	fi
	[ "$NEED_RUNSC" = 0 ] || plan "gVisor (runsc) nach $GVISOR_DIR, Aufruf über $RUNSC"
}

# choose_pool finds a range for the networks of the customers that no route of the host uses.
choose_pool() {
	routes=$(ip -4 route show table all 2>/dev/null | awk '
		/ dev (docker0|br-|veth)/ { next }
		{ n = $1; if ($1 ~ /^(local|broadcast|blackhole|unreachable|prohibit|throw|unicast)$/) n = $2 }
		n ~ /^[0-9.]+(\/[0-9]+)?$/ && n !~ /^(127|0)\./ { print n }' | sort -u)
	for p in ${OPT_POOL:-$POOLS}; do
		# shellcheck disable=SC2086 # list of networks
		if [ -z "$routes" ] || ! overlaps "$p" $routes; then
			POOL="$p"
			return 0
		fi
	done
	POOL=""
}

fresh_daemon_json() { # pool
	cat <<EOF
{
  "runtimes": {
    "runsc": {
      "path": "$RUNSC"
    }
  },
  "default-address-pools": [
    {
      "base": "$1",
      "size": 24
    }
  ],
  "dns": [
    "9.9.9.9",
    "1.1.1.1"
  ],
  "log-driver": "json-file",
  "log-opts": {
    "max-size": "10m",
    "max-file": "3"
  },
  "live-restore": true
}
EOF
}

# check_daemon_json prepares the new daemon.json. Values that are there stay; one that a cloud host
# cannot live with is a problem for the operator to solve.
check_daemon_json() {
	choose_pool
	if [ ! -s "$DAEMON_JSON" ]; then
		if [ -z "$POOL" ]; then
			problem "Kein freier Adressbereich für die Netze der Kunden gefunden${OPT_POOL:+ ($OPT_POOL ist belegt)}. Nenne mit --pool einen, z. B. --pool 10.64.0.0/14."
			return 0
		fi
		fresh_daemon_json "$POOL" >"$TMP_DIR/daemon.new"
		NEED_DAEMON=1
		plan "Docker einstellen: $DAEMON_JSON neu (gVisor, Adressbereich $POOL, DNS 9.9.9.9 und 1.1.1.1, Log-Größe, live-restore)"
		return 0
	fi
	if ! have python3; then
		for p in $OPT_POOL $POOLS; do
			fresh_daemon_json "$p" >"$TMP_DIR/daemon.same"
			if cmp -s "$TMP_DIR/daemon.same" "$DAEMON_JSON"; then return 0; fi
		done
		problem "$DAEMON_JSON gibt es schon. Zum Ergänzen braucht das Skript python3 (apt-get install -y python3)."
		return 0
	fi
	python3 -I - "$DAEMON_JSON" "$TMP_DIR/daemon.new" "$RUNSC" "$POOL" "$TMP_DIR" <<'PY' || die "$DAEMON_JSON ließ sich nicht auswerten."
import ipaddress, json, os, sys

path, target, runsc, pool, tmp = sys.argv[1:6]
added = []


def write(name, text):
    with open(os.path.join(tmp, name), "a", encoding="utf-8") as f:
        f.write("  - " + path + ": " + text + "\n")


def problem(text):
    write("problems", text)


def note(text):
    write("notes", text)


def add(key, value):
    cfg[key] = value
    added.append(key)


try:
    with open(path, encoding="utf-8") as f:
        cfg = json.load(f)
    if not isinstance(cfg, dict):
        raise ValueError("kein JSON-Objekt")
except ValueError as e:
    problem("Die Datei ist kein gültiges JSON (%s). Korrigiere sie zuerst." % e)
    sys.exit(0)

runtimes = cfg.get("runtimes") or {}
if "runsc" not in runtimes:
    add("runtimes", dict(runtimes, runsc={"path": runsc}))
elif runtimes["runsc"].get("path") != runsc and not os.access(runtimes["runsc"].get("path") or "", os.X_OK):
    problem("Die Runtime runsc zeigt auf %s, dort liegt kein Programm. Entferne den Eintrag." % runtimes["runsc"].get("path"))

if not cfg.get("default-address-pools"):
    if pool:
        add("default-address-pools", [{"base": pool, "size": 24}])
    else:
        problem("Kein freier Adressbereich für die Netze der Kunden gefunden. Nenne mit --pool einen, z. B. --pool 10.64.0.0/14.")
else:
    count = 0
    for p in cfg["default-address-pools"]:
        try:
            net = ipaddress.ip_network(p["base"], strict=False)
            if net.version == 4 and int(p["size"]) >= net.prefixlen:
                count += 2 ** (int(p["size"]) - net.prefixlen)
        except (KeyError, TypeError, ValueError):
            pass
    if count < 256:
        problem("default-address-pools reicht nur für %d Netze, nötig sind mindestens 256. Vergrößere den Bereich oder entferne den Eintrag, dann setzt ihn das Skript." % count)

if not cfg.get("dns"):
    add("dns", ["9.9.9.9", "1.1.1.1"])
else:
    for a in cfg["dns"]:
        try:
            private = not ipaddress.ip_address(a).is_global
        except ValueError:
            private = True
        if private:
            problem("Der DNS-Server %s ist intern, Container erreichen ihn durch die Firewall nicht. Trage einen öffentlichen ein, z. B. 9.9.9.9." % a)

driver = cfg.get("log-driver", "json-file")
if driver == "json-file":
    opts = dict(cfg.get("log-opts") or {})
    if "max-size" not in opts:
        opts["max-size"] = "10m"
        opts.setdefault("max-file", "3")
        cfg.setdefault("log-driver", driver)
        add("log-opts", opts)
elif driver != "local":
    note("log-driver ist %s. Achte selbst darauf, dass die Logs die Platte nicht füllen." % driver)

if "live-restore" not in cfg:
    add("live-restore", True)
elif cfg["live-restore"] is not True:
    note("live-restore ist aus. Startet Docker neu, stehen alle Container der Kunden kurz still.")

for key, want in (("iptables", True), ("ip-forward", True), ("ip-masq", True), ("firewall-backend", "iptables"), ("bridge", "")):
    if cfg.get(key, want) != want:
        problem("%s steht auf %s. Die Firewall für Container braucht die Voreinstellung; entferne den Eintrag." % (key, json.dumps(cfg[key])))

if added:
    with open(target, "w", encoding="utf-8") as f:
        json.dump(cfg, f, indent=2, ensure_ascii=False)
        f.write("\n")
    with open(os.path.join(tmp, "daemon.added"), "w", encoding="utf-8") as f:
        f.write(", ".join(added))
PY
	if [ -s "$TMP_DIR/daemon.new" ]; then
		NEED_DAEMON=1
		plan "Docker einstellen: $DAEMON_JSON ergänzen ($(cat "$TMP_DIR/daemon.added")); Vorhandenes bleibt, die alte Fassung wird gesichert"
	fi
}

write_firewall() {
	cat <<'EOF'
#!/bin/sh
# Angelegt von cloud-host.sh (CON10ER Cloud). Eigene Änderungen ersetzt der nächste Lauf nach einer Sicherung.
#
# Regeln für Container: kein Weg zu Metadaten des Anbieters, in interne Netze, zum Host selbst und zu
# Port 25. Sie gelten nur für Verkehr aus den Netzen von Docker (docker0, br-…), nie für SSH oder andere
# Verbindungen zum Host. Verkehr innerhalb eines Stacks bleibt erlaubt, verschiedene Netze trennt Docker.
set -eu
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

card() { ip "$1" route show default 2>/dev/null | awk '{ for (i = 1; i < NF; i++) if ($i == "dev") { print $(i + 1); exit } }'; }

# rules prints both chains; iptables-restore replaces them in one step, so they are never missing.
rules() { # -4|-6 metadata-networks private-networks
	out=$(card "$1")
	case "$out" in
	docker0 | br-*)
		echo "Die Netzkarte ins Internet heißt $out wie ein Netz von Docker; keine Regeln gesetzt." >&2
		exit 1
		;;
	esac
	echo '*filter'
	echo ':C10-CLOUD - [0:0]'
	echo ':C10-HOST - [0:0]'
	echo '-A C10-CLOUD -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN'
	for n in $2; do echo "-A C10-CLOUD -d $n -j DROP"; done
	echo '-A C10-CLOUD -o docker0 -j RETURN'
	echo '-A C10-CLOUD -o br-+ -j RETURN'
	for n in $3; do echo "-A C10-CLOUD -d $n -j DROP"; done
	echo '-A C10-CLOUD -p tcp -m tcp --dport 25 -j REJECT'
	[ -z "$out" ] || echo "-A C10-CLOUD ! -o $out -j DROP" # further network cards
	echo '-A C10-CLOUD -j RETURN'
	echo '-A C10-HOST -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN'
	if [ "$1" = -6 ]; then # neighbour discovery
		echo '-A C10-HOST -p ipv6-icmp -m icmp6 --icmpv6-type 135 -j RETURN'
		echo '-A C10-HOST -p ipv6-icmp -m icmp6 --icmpv6-type 136 -j RETURN'
	fi
	echo '-A C10-HOST -j DROP'
	echo 'COMMIT'
}

jumps() { # iptables|ip6tables
	"$1" -w -N DOCKER-USER 2>/dev/null || true # before the first start of Docker
	for i in docker0 br-+; do
		"$1" -w -C DOCKER-USER -i "$i" -j C10-CLOUD 2>/dev/null || "$1" -w -I DOCKER-USER -i "$i" -j C10-CLOUD
		"$1" -w -C INPUT -i "$i" -j C10-HOST 2>/dev/null || "$1" -w -I INPUT -i "$i" -j C10-HOST
	done
}

rules4=$(rules -4 169.254.0.0/16 "10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10")
printf '%s\n' "$rules4" | iptables-restore -w --noflush
jumps iptables

if [ -e /proc/net/if_inet6 ] && ip6tables -w -n -L INPUT >/dev/null 2>&1; then
	rules6=$(rules -6 "fe80::/10 fd00:ec2::/32" "fc00::/7")
	printf '%s\n' "$rules6" | ip6tables-restore -w --noflush
	jumps ip6tables
fi
EOF
}

write_unit() {
	cat <<EOF
# Angelegt von cloud-host.sh (CON10ER Cloud).
[Unit]
Description=Firewall für Container der CON10ER Cloud
After=docker.service
Requires=docker.service
PartOf=docker.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=$FIREWALL

[Install]
WantedBy=multi-user.target docker.service
EOF
}

write_dropin() {
	cat <<EOF
# Angelegt von cloud-host.sh (CON10ER Cloud).
#
# Images lädt der Docker-Dienst. Ohne diese Grenze könnte ein Kunde ihn mit einer Image-Adresse wie
# 10.0.0.5:5000/x in interne Netze schicken. Die Firewall steht schon, bevor Docker Container startet.
[Service]
ExecStartPre=-$FIREWALL
IPAddressDeny=$DENY_NETS
EOF
	for a in $ALLOW; do say "IPAddressAllow=$a"; done
}

# check_files compares the files of this script with the ones on the host.
check_files() {
	write_firewall >"$TMP_DIR/firewall"
	write_unit >"$TMP_DIR/unit"
	write_dropin >"$TMP_DIR/dropin"
	if ! cmp -s "$TMP_DIR/firewall" "$FIREWALL" || [ ! -x "$FIREWALL" ]; then NEED_FIREWALL=1; fi
	if ! cmp -s "$TMP_DIR/unit" "$FIREWALL_UNIT" || ! systemctl is-enabled --quiet "$FIREWALL_NAME" 2>/dev/null; then NEED_UNIT=1; fi
	cmp -s "$TMP_DIR/dropin" "$DROPIN" || NEED_DROPIN=1
	if [ "$NEED_FIREWALL$NEED_UNIT" != 00 ]; then
		plan "Firewall für Container: $FIREWALL und $FIREWALL_NAME (sperrt Metadaten, interne Netze, den Host und Port 25; SSH bleibt, wie es ist)"
	fi
	[ "$NEED_DROPIN" = 0 ] || plan "Docker-Dienst: kein Zugriff auf interne Netze${ALLOW:+ außer $ALLOW} ($DROPIN)"
	if systemctl is-active --quiet firewalld 2>/dev/null; then
		note "firewalld ist aktiv. Nach firewall-cmd --reload führe systemctl restart $FIREWALL_NAME aus."
	fi
}

# check_agent finds out whether the agent still has to be started or connected. An agent that has been
# enrolled keeps its certificate in its volume and needs no token.
check_agent() {
	exists=0
	data=""
	if [ "$HAVE_DOCKER" = 1 ]; then
		if docker container inspect "$AGENT" >/dev/null 2>&1 </dev/null; then
			exists=1
			data=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/var/lib/con10er-agent"}}{{.Source}}{{end}}{{end}}' "$AGENT" </dev/null)
		else
			data=$(docker volume inspect --format '{{.Mountpoint}}' "$AGENT" 2>/dev/null </dev/null || true)
		fi
	fi
	remove="docker rm -f $AGENT; docker volume rm $AGENT"
	if [ -n "$data" ] && [ -e "$data/agent.crt" ]; then
		SAVED_SERVER=$(sed -n 's/.*"serverUrl"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$data/agent.json" 2>/dev/null | head -n 1)
		if [ -n "$OPT_SERVER" ] && [ -n "$SAVED_SERVER" ] && [ "$OPT_SERVER" != "$SAVED_SERVER" ]; then
			problem "Der Agent gehört schon zu $SAVED_SERVER. Soll er wechseln, entferne ihn zuerst: $remove"
			return 0
		fi
		if [ -n "$TOKEN" ]; then
			note "Dieser Server ist schon mit CON10ER verbunden, das neue Token wird nicht gebraucht. Willst du ihn als neuen Host anmelden, entferne den Agent und starte das Skript erneut: $remove"
			TOKEN=""
		fi
		if [ "$exists" = 1 ] && [ "$(docker inspect --format '{{.HostConfig.NetworkMode}}' "$AGENT" </dev/null)" = host ]; then
			if [ "$(docker inspect --format '{{.State.Running}}' "$AGENT" </dev/null)" != true ]; then
				NEED_AGENT=start
				plan "Agent starten"
			fi
			return 0
		fi
		NEED_AGENT=create
		plan "Agent im Netz des Hosts neu starten, die Anbindung an CON10ER bleibt"
		return 0
	fi
	NEED_AGENT=create
	if [ -z "$TOKEN" ] || [ -z "$OPT_SERVER" ] || [ -z "$OPT_FINGERPRINT" ]; then
		if [ "$OPT_CHECK" = 1 ]; then
			plan "Agent mit CON10ER verbinden (den Befehl dafür zeigt $UI_PATH › Neuen Cloud-Host einrichten)"
		else
			problem "Token, --server oder --fingerprint fehlt. Kopiere den ganzen Befehl aus CON10ER: $UI_PATH › Neuen Cloud-Host einrichten."
		fi
		return 0
	fi
	reachable "$OPT_SERVER" || problem "CON10ER ist unter $OPT_SERVER von hier aus nicht erreichbar. Prüfe Adresse, DNS und Firewall."
	plan "Agent starten und mit $OPT_SERVER verbinden"
}

# --- changes ----------------------------------------------------------------------------------

run_apt() {
	DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l apt-get -q -o DPkg::Lock::Timeout=300 "$@" </dev/null >"$TMP_DIR/apt.log" 2>&1 || {
		tail -n 20 "$TMP_DIR/apt.log" >&2
		die "apt-get $1 ist fehlgeschlagen. Behebe die Ursache und starte das Skript erneut; Erledigtes überspringt es."
	}
}

wait_docker() {
	end=$(($(date +%s) + 120))
	while [ "$(date +%s)" -lt "$end" ]; do
		if docker info >/dev/null 2>&1 </dev/null; then return 0; fi
		sleep 1
	done
	return 1
}

install_docker() {
	step "Installiere Docker aus der Paketquelle von Docker"
	fetch "$DOCKER_REPO/$OS_ID/gpg" "$TMP_DIR/docker.asc" || die "Der Schlüssel der Docker-Paketquelle ließ sich nicht laden."
	install -d -m 0755 /etc/apt/keyrings
	install -m 0644 "$TMP_DIR/docker.asc" /etc/apt/keyrings/docker.asc
	if ! grep -rqsF "$DOCKER_REPO" /etc/apt/sources.list /etc/apt/sources.list.d; then
		say "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] $DOCKER_REPO/$OS_ID $OS_CODENAME stable" >"$TMP_DIR/docker.list"
		install -m 0644 "$TMP_DIR/docker.list" /etc/apt/sources.list.d/docker.list
	fi
	run_apt update
	run_apt install -y ca-certificates iptables docker-ce docker-ce-cli containerd.io
	systemctl enable --now docker >/dev/null 2>&1 || true
	wait_docker || die "Docker startet nicht. Ursache: journalctl -u docker -n 50"
	say "    Docker $(docker version --format '{{.Server.Version}}' </dev/null) läuft."
}

create_swap() {
	step "Lege $OPT_SWAP GB Swap an"
	if { fallocate -l "${OPT_SWAP}G" "$SWAPFILE" 2>/dev/null || dd if=/dev/zero of="$SWAPFILE" bs=1M count=$((OPT_SWAP * 1024)) 2>/dev/null; } &&
		chmod 600 "$SWAPFILE" && mkswap "$SWAPFILE" >/dev/null 2>&1 && swapon "$SWAPFILE" 2>/dev/null; then
		grep -q "^$SWAPFILE " /etc/fstab || say "$SWAPFILE none swap sw 0 0" >>/etc/fstab
	else
		rm -f /swapfile # created just now, check_swap makes sure that there was none
		warn "Swap ließ sich nicht anlegen (Dateisystem?). Der Rest geht weiter."
	fi
}

# install_runsc puts each version into its own directory and then turns the link: containers that are
# running keep the files they were started with.
install_runsc() {
	step "Installiere gVisor und prüfe die Prüfsumme"
	if have bzip2; then
		file=gvisor.tar.bz2
	elif have zstd; then
		file=gvisor.tar.zstd
	elif have apt-get; then
		run_apt update
		run_apt install -y bzip2
		file=gvisor.tar.bz2
	else
		die "Zum Entpacken von gVisor fehlt bzip2. Installiere es und starte das Skript erneut."
	fi
	url="$GVISOR_URL/$(uname -m)/$file"
	fetch "$url.sha512" "$TMP_DIR/gvisor.sha512" || die "Die Prüfsumme von gVisor ließ sich nicht laden ($url.sha512)."
	fetch "$url" "$TMP_DIR/$file" || die "gVisor ließ sich nicht laden ($url)."
	expected=$(awk 'NR == 1 { print $1 }' "$TMP_DIR/gvisor.sha512")
	actual=$(sha512sum "$TMP_DIR/$file" | awk '{ print $1 }')
	if [ -z "$expected" ] || [ "$expected" != "$actual" ]; then
		die "Die Prüfsumme von gVisor stimmt nicht. Es wurde nicht installiert; versuche es später erneut."
	fi
	unpacked="$TMP_DIR/gvisor"
	mkdir "$unpacked"
	tar -xf "$TMP_DIR/$file" --no-same-owner -C "$unpacked" </dev/null || die "gVisor ließ sich nicht entpacken."
	version=$("$unpacked/runsc" --version 2>/dev/null </dev/null | awk 'NR == 1 { print $NF }' | tr -cd 'A-Za-z0-9._-')
	[ -n "$version" ] || die "Das geladene gVisor startet auf diesem Server nicht."
	if [ ! -e "$GVISOR_DIR/$version/runsc" ]; then
		install -d -m 0755 "$GVISOR_DIR" "$GVISOR_DIR/$version"
		cp -R "$unpacked/." "$GVISOR_DIR/$version/"
		chmod -R u=rwX,go=rX "$GVISOR_DIR/$version" # sandboxes run as an unprivileged user
	fi
	ln -sfn "$GVISOR_DIR/$version/runsc" "$RUNSC.new"
	mv -f "$RUNSC.new" "$RUNSC"
	say "    $version, Prüfsumme in Ordnung"
}

keep_copy() { # file -> BACKUP
	BACKUP=""
	[ -e "$1" ] || return 0
	BACKUP="$1.$(date +%Y%m%d-%H%M%S).bak"
	cp -p "$1" "$BACKUP"
	say "    Bisherige Fassung gesichert: $BACKUP"
}

# restore_docker brings the settings from before back after a failed start.
restore_docker() { # had-dropin
	if [ "$NEED_DAEMON" = 1 ]; then
		if [ -n "$BACKUP" ]; then cp -p "$BACKUP" "$DAEMON_JSON"; else rm -f /etc/docker/daemon.json; fi
	fi
	if [ "$1" = 1 ]; then
		cp "$TMP_DIR/dropin.old" "$DROPIN"
	else
		rm -f /etc/systemd/system/docker.service.d/con10er-cloud.conf
	fi
	systemctl daemon-reload
	systemctl reset-failed docker 2>/dev/null || true
	systemctl restart docker </dev/null || true
}

configure_docker() {
	if [ "$NEED_FIREWALL" = 1 ]; then
		step "Richte die Firewall für Container ein"
		keep_copy "$FIREWALL"
		install -m 0755 "$TMP_DIR/firewall" "$FIREWALL"
	fi
	[ "$NEED_UNIT" = 0 ] || install -m 0644 "$TMP_DIR/unit" "$FIREWALL_UNIT"
	if [ "$NEED_DAEMON$NEED_DROPIN" != 00 ]; then
		step "Stelle Docker ein und starte es neu"
		BACKUP=""
		if [ "$NEED_DAEMON" = 1 ]; then
			if ! dockerd --validate --config-file "$TMP_DIR/daemon.new" >"$TMP_DIR/validate" 2>&1 </dev/null; then
				cat "$TMP_DIR/validate" >&2
				die "Docker lehnt die neue daemon.json ab. $DAEMON_JSON bleibt unverändert."
			fi
			[ -d "${DAEMON_JSON%/*}" ] || install -d -m 0755 "${DAEMON_JSON%/*}"
			keep_copy "$DAEMON_JSON"
			install -m 0644 "$TMP_DIR/daemon.new" "$DAEMON_JSON"
		fi
		had_dropin=0
		if [ -e "$DROPIN" ]; then
			had_dropin=1
			cp "$DROPIN" "$TMP_DIR/dropin.old"
		fi
		[ -d "${DROPIN%/*}" ] || install -d -m 0755 "${DROPIN%/*}"
		install -m 0644 "$TMP_DIR/dropin" "$DROPIN"
		systemctl daemon-reload
		if ! systemctl restart docker </dev/null || ! wait_docker; then
			journalctl -u docker -n 15 --no-pager >&2 2>/dev/null || true
			restore_docker "$had_dropin"
			die "Docker startete mit den neuen Einstellungen nicht. Die alten sind wieder in Kraft, die Ursache steht oben."
		fi
	fi
	if [ "$NEED_FIREWALL$NEED_UNIT" != 00 ]; then
		systemctl daemon-reload
		systemctl enable "$FIREWALL_NAME" >/dev/null 2>&1
		if ! systemctl restart "$FIREWALL_NAME" </dev/null; then
			journalctl -u "$FIREWALL_NAME" -n 15 --no-pager >&2 2>/dev/null || true
			die "Die Firewall für Container ließ sich nicht setzen. Der Agent wurde nicht gestartet, der Server ist noch kein Cloud-Host."
		fi
	fi
}

mask() { sed 's/c10e_[A-Za-z0-9_-]*/c10e_…/g'; }

create_agent() {
	image="${OPT_IMAGE:-$AGENT_IMAGE}"
	: >"$TMP_DIR/agent.env"
	if [ -n "$TOKEN" ]; then
		# A file, so that the token shows up in no process list.
		{
			say "CON10ER_SERVER_URL=$OPT_SERVER"
			say "CON10ER_ENROLL_TOKEN=$TOKEN"
			say "CON10ER_CA_FINGERPRINT=$OPT_FINGERPRINT"
		} >"$TMP_DIR/agent.env"
	else
		if docker container inspect "$AGENT" >/dev/null 2>&1 </dev/null; then # enrolled: keep image and settings
			[ -n "$OPT_IMAGE" ] || image=$(docker inspect --format '{{.Config.Image}}' "$AGENT" </dev/null)
			docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$AGENT" </dev/null |
				grep '^CON10ER_' | grep -v -e '^CON10ER_ENROLL_TOKEN=' -e '^CON10ER_AGENT_DATA_DIR=' >"$TMP_DIR/agent.env" || true
		fi
		grep -q '^CON10ER_SERVER_URL=' "$TMP_DIR/agent.env" || say "CON10ER_SERVER_URL=$SAVED_SERVER" >>"$TMP_DIR/agent.env"
	fi
	docker pull -q "$image" >/dev/null </dev/null || docker image inspect "$image" >/dev/null 2>&1 </dev/null ||
		die "Das Image des Agents ließ sich nicht laden: $image"
	docker rm -f "$AGENT" >/dev/null 2>&1 </dev/null || true
	set -- --network host
	[ "$USERNS" = 0 ] || set -- "$@" --userns host
	docker run -d --name "$AGENT" --restart unless-stopped --runtime runc "$@" \
		-v /var/run/docker.sock:/var/run/docker.sock -v "$AGENT:/var/lib/con10er-agent" \
		--read-only --security-opt no-new-privileges:true \
		--env-file "$TMP_DIR/agent.env" "$image" >/dev/null </dev/null
}

start_agent() {
	step "Starte den Agent und warte auf die Verbindung"
	since=$(date +%s)
	if [ "$NEED_AGENT" = start ]; then
		docker start "$AGENT" >/dev/null </dev/null
	else
		create_agent
	fi
	while [ "$(date +%s)" -lt $((since + 90)) ]; do
		docker logs --since "$since" "$AGENT" >"$TMP_DIR/agent.log" 2>&1 </dev/null || true
		if grep -q 'connected to server' "$TMP_DIR/agent.log"; then
			say "    Der Agent ist mit CON10ER verbunden."
			return 0
		fi
		if grep -q 'enrollment: .*(401' "$TMP_DIR/agent.log"; then break; fi # wrong or used token
		sleep 1
	done
	docker logs --tail 5 "$AGENT" 2>&1 </dev/null | mask >&2
	if [ -n "$TOKEN" ]; then
		docker rm -f "$AGENT" >/dev/null 2>&1 </dev/null || true
		die "Der Agent konnte sich nicht mit CON10ER verbinden, Meldung oben. Ist das Token abgelaufen (15 Minuten) oder schon benutzt, erzeuge in CON10ER einen neuen Befehl und führe ihn aus. Alles andere ist fertig und wird übersprungen."
	fi
	die "Der Agent läuft, erreicht CON10ER aber nicht, Meldung oben. Er versucht es weiter."
}

# --- self-test --------------------------------------------------------------------------------

good() { printf '  ok       %s\n' "$*"; }
bad() {
	printf '  FEHLER   %s\n' "$*"
	FAILED=$((FAILED + 1))
}
hint() { printf '  Hinweis  %s\n' "$*"; }
found() { grep -qx "$1" "$TMP_DIR/probe"; }

self_test() {
	step "Prüfe, was ein Container von Kunden erreichen kann"
	if ! docker image inspect "$PROBE_IMAGE" >/dev/null 2>&1 </dev/null &&
		! docker pull -q "$PROBE_IMAGE" >/dev/null 2>"$TMP_DIR/pull" </dev/null; then
		cat "$TMP_DIR/pull" >&2
		bad "Docker kann keine Images laden. Prüfe DNS und Internetzugang des Servers."
		return 0
	fi
	good "Docker lädt Images"
	# shellcheck disable=SC2016 # runs in the container
	probe='grep -qi gvisor /proc/version && echo gvisor
gw=$(ip route | awk "/^default/ { print \$3; exit }")
try() { nc -z -w 3 "$2" "$3" >/dev/null 2>&1 && echo "open $1"; }
try metadata 169.254.169.254 80
try host "$gw" 22
try web 1.1.1.1 443
nslookup con10er.com >/dev/null 2>&1 && echo dns
try smtp smtp.gmail.com 25
[ -e /proc/net/if_inet6 ] && echo ipv6
[ "$({ printf "\043"; head -c 47 /dev/zero; } | timeout 5 nc -u -w 3 pool.ntp.org 123 2>/dev/null | head -c 48 | wc -c)" -eq 48 ] && echo ntp
echo done'
	if ! docker run --rm --runtime runsc --label io.con10er.helper=cloud-host --cap-drop ALL --security-opt no-new-privileges:true \
		"$PROBE_IMAGE" sh -c "$probe" >"$TMP_DIR/probe" 2>"$TMP_DIR/probe.err" </dev/null || ! found 'done'; then
		cat "$TMP_DIR/probe.err" >&2
		bad "Ein Test-Container mit gVisor startet nicht, Meldung oben."
		return 0
	fi
	if found gvisor; then good "Container laufen getrennt vom Host (gVisor)"; else bad "Der Test-Container lief nicht mit gVisor."; fi
	if found "open metadata"; then bad "Container erreichen die Metadaten des Anbieters (169.254.169.254)."; else good "Metadaten des Anbieters gesperrt"; fi
	if found "open host"; then bad "Container erreichen den SSH-Port dieses Servers."; else good "Der Server selbst ist für Container gesperrt"; fi
	if found "open smtp"; then bad "Container können E-Mails über Port 25 verschicken."; else good "Port 25 gesperrt (kein Spam)"; fi
	if found "open web"; then good "Internet aus Containern erreichbar"; else bad "Container erreichen das Internet nicht (1.1.1.1, Port 443)."; fi
	if found dns; then good "Namensauflösung in Containern"; else bad "Container können keine Namen auflösen. Erlaubt eine Firewall vor dem Server Port 53 (UDP) zu den DNS-Servern in $DAEMON_JSON?"; fi
	found ipv6 || hint "Container haben kein IPv6. Einzelne Apps starten so nicht (BookStack, Paperless-ngx)."
	found ntp || hint "Container erreichen keinen Zeitserver (UDP 123). Einzelne Apps starten so nicht (Joplin)."

	# A closed port says little about the rules, so look at them as well.
	complete=1
	for i in docker0 br-+; do
		iptables -w -C DOCKER-USER -i "$i" -j C10-CLOUD 2>/dev/null || complete=0
		iptables -w -C INPUT -i "$i" -j C10-HOST 2>/dev/null || complete=0
	done
	iptables -w -C C10-CLOUD -d 10.0.0.0/8 -j DROP 2>/dev/null || complete=0
	iptables -w -C C10-HOST -j DROP 2>/dev/null || complete=0
	if [ "$complete" = 1 ] && systemctl is-active --quiet "$FIREWALL_NAME" && systemctl is-enabled --quiet "$FIREWALL_NAME"; then
		good "Firewall-Regeln aktiv, auch nach einem Neustart"
	else
		bad "Die Firewall-Regeln fehlen ganz oder teilweise. Setze sie mit: systemctl restart $FIREWALL_NAME"
	fi

	# The address of docker0 is in a private network and always there. Without the limit its closed port 1
	# answers "connection refused" at once, with it the packets vanish and docker pull waits.
	gateway=$(docker network inspect --format '{{range .IPAM.Config}}{{println .Gateway}}{{end}}' bridge 2>/dev/null </dev/null | grep -v : | head -n 1)
	proxy=$(docker info --format '{{.HTTPProxy}}{{.HTTPSProxy}}' 2>/dev/null </dev/null || true)
	# shellcheck disable=SC2086 # list of addresses
	if ! systemctl show docker -p IPAddressDeny | grep -q '10\.0\.0\.0/8'; then
		bad "Der Docker-Dienst ist nicht auf öffentliche Adressen begrenzt. Es fehlt: $DROPIN"
	elif [ -n "$proxy" ]; then
		hint "Docker lädt Images über einen Proxy. Sorge dafür, dass der Proxy keine internen Adressen erreicht."
	elif [ -z "$gateway" ] || { [ -n "$ALLOW" ] && overlaps "$gateway" $ALLOW; }; then
		hint "Ob der Docker-Dienst interne Netze erreicht, ließ sich nicht prüfen."
	else
		status=0
		timeout 10 docker pull "$gateway:1/con10er-probe" >"$TMP_DIR/deny" 2>&1 </dev/null || status=$?
		if [ "$status" = 124 ]; then
			good "Der Docker-Dienst erreicht keine internen Netze${ALLOW:+ außer $ALLOW}"
		else
			bad "Der Docker-Dienst ist nicht auf öffentliche Adressen begrenzt (IPAddressDeny wirkt nicht)."
		fi
	fi
	if [ "$(docker inspect --format '{{.State.Running}} {{.HostConfig.NetworkMode}}' "$AGENT" 2>/dev/null </dev/null || true)" = "true host" ]; then
		good "Der Agent läuft"
	else
		bad "Der Agent läuft nicht."
	fi
}

# --- main -------------------------------------------------------------------------------------

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--server | --fingerprint | --image | --allow | --pool | --swap)
			[ $# -ge 2 ] || die "$1 braucht einen Wert."
			case "$1" in
			--server) OPT_SERVER="$2" ;;
			--fingerprint) OPT_FINGERPRINT="$2" ;;
			--image) OPT_IMAGE="$2" ;;
			--allow) OPT_ALLOW="$OPT_ALLOW $2" ;;
			--pool) OPT_POOL="$2" ;;
			--swap) OPT_SWAP="$2" ;;
			esac
			shift 2
			;;
		--update-gvisor) OPT_UPDATE_GVISOR=1 && shift ;;
		--check) OPT_CHECK=1 && shift ;;
		-y | --yes) OPT_YES=1 && shift ;;
		-h | --help)
			usage
			exit 0
			;;
		*) die "Unbekannte Option: $1 (Hilfe: --help)" ;;
		esac
	done
	OPT_SERVER="${OPT_SERVER%/}"
	case "$OPT_SERVER" in
	'' | http://?* | https://?*) ;;
	*) die "--server braucht eine Adresse mit https:// oder http://." ;;
	esac
	case "$OPT_SERVER$OPT_FINGERPRINT$OPT_IMAGE$TOKEN" in
	*[!][A-Za-z0-9._:/@%=+-]*) die "--server, --fingerprint, --image oder das Token enthält unerlaubte Zeichen. Kopiere den Befehl noch einmal vollständig." ;;
	esac
	for a in $OPT_ALLOW; do
		valid_net "$a" || die "Ungültige Adresse für --allow: $a (erwartet z. B. 10.0.0.2 oder 10.0.0.0/24)"
	done
	if [ -n "$OPT_POOL" ]; then
		valid_net "$OPT_POOL" || die "Ungültiges Netz für --pool: $OPT_POOL (erwartet z. B. 10.64.0.0/14)"
		if [ "${OPT_POOL#*/}" = "$OPT_POOL" ] || [ "${OPT_POOL#*/}" -gt 16 ] || ! overlaps "$OPT_POOL" 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10; then
			die "--pool braucht ein privates Netz mit mindestens 256 Teilnetzen, z. B. 10.64.0.0/14 (höchstens /16)."
		fi
	fi
	case "$OPT_SWAP" in
	'') ;;
	*[!0-9]* | 0*) die "--swap braucht eine Größe in GB, z. B. --swap 4." ;;
	*) [ "$OPT_SWAP" -le 64 ] || die "--swap: höchstens 64 GB." ;;
	esac
}

show() { # title file
	[ -s "$TMP_DIR/$2" ] || return 0
	say ""
	say "$1"
	cat "$TMP_DIR/$2"
}

main() {
	parse_args "$@"
	umask 077
	TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/con10er-cloud-host.XXXXXX")
	trap 'rm -rf "${TMP_DIR:?}"' EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	detect_tty

	say "CON10ER Cloud – Host einrichten"
	step "Prüfe den Server (es wird noch nichts geändert)"
	check_system
	check_docker
	check_server_here
	[ "$NEED_DOCKER" = 0 ] || plan "Docker aus der offiziellen Paketquelle installieren"
	check_dns
	check_swap
	check_runsc
	check_daemon_json
	check_files
	check_agent

	show "Hinweise:" notes
	if [ -s "$TMP_DIR/problems" ]; then
		show "So kann dieser Server noch kein Cloud-Host werden:" problems
		say ""
		die "Behebe diese Punkte und starte das Skript erneut. Nichts wurde geändert."
	fi

	if [ "$OPT_CHECK" = 1 ] && [ -s "$TMP_DIR/plan" ]; then
		show "Das würde das Skript noch einrichten:" plan
		say ""
		say "Der Server ist geeignet, aber noch nicht fertig eingerichtet. Geändert wurde nichts."
		exit 1
	elif [ -s "$TMP_DIR/plan" ]; then
		show "Das richtet das Skript ein:" plan
		say ""
		confirm "Jetzt einrichten?" || die "Abgebrochen, nichts wurde geändert."
		[ "$NEED_DOCKER" = 0 ] || install_docker
		[ "$NEED_SWAP" = 0 ] || create_swap
		[ "$NEED_RUNSC" = 0 ] || install_runsc
		configure_docker
		[ -z "$NEED_AGENT" ] || start_agent
	else
		say "Alles ist schon eingerichtet, es gibt nichts zu ändern."
	fi
	self_test

	say ""
	if [ "$FAILED" != 0 ]; then
		die "$FAILED Prüfung(en) fehlgeschlagen. Nimm den Server so nicht in die CON10ER Cloud auf. Anleitung: $DOCS_URL"
	fi
	say "Fertig: Der Server ist bereit für CON10ER Cloud."
	say "  Weiter in CON10ER unter $UI_PATH: Dort nimmst du ihn auf."
	say "  Später noch einmal prüfen: dieses Skript mit --check ausführen."
}

main "$@"
