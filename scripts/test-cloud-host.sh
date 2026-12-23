#!/bin/sh
# Tests the checks of scripts/cloud-host.sh: scripts/test-cloud-host.sh
#
# Runs a copy with all paths moved into a temporary directory and with stand-ins for docker, systemctl, ip
# and curl, always with --check or without a token. Nothing on this machine changes, neither Docker nor
# root is needed. Needs python3; with shellcheck it also looks at the firewall script inside.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
W=$(mktemp -d)
trap 'rm -rf "${W:?}"' EXIT
B=$W/bin
D=$W/fake
mkdir -p "$B" "$W/etc/docker" "$W/etc/systemd" "$W/proc/net" "$W/run/systemd/system" "$W/net" "$W/usr/local/bin" "$W/var/lib/docker" "$W/opt"

fail() {
	printf 'FEHLER: %s\n' "$*" >&2
	[ ! -f "$W/out" ] || cat "$W/out" >&2
	exit 1
}

sed -e "s#/etc/#$W/etc/#g" -e "s#/proc/net/#$W/proc/net/#g" -e "s#/proc/\[#$W/proc/[#g" -e "s#/run/systemd/system#$W/run/systemd/system#g" \
	-e "s#/sys/class/net/#$W/net/#g" -e "s#/usr/local/#$W/usr/local/#g" -e "s#/var/lib/docker#$W/var/lib/docker#g" -e "s#/opt/con10er#$W/opt/con10er#g" \
	"$root/scripts/cloud-host.sh" >"$W/cloud-host.sh"

# --- stand-ins --------------------------------------------------------------------------------
cat >"$B/docker" <<'EOF'
#!/bin/sh
case "$*" in
"--version") echo "Docker version 29.1.0" ;;
"version "*) echo 29.1.0 ;;
"info --format {{.Swarm"*) cat "$FAKE/swarm" ;;
"info --format {{.Sec"*) echo "[name=apparmor name=seccomp,profile=builtin]" ;;
"info") ;;
"ps -aq --filter label=io.con10er.role=server") cat "$FAKE/server" ;;
"ps -a "*) cat "$FAKE/containers" ;;
"volume ls "*) cat "$FAKE/volumes" ;;
"network ls "*) echo 0123456789abcdef ;;
*) exit 1 ;;
esac
EOF
cat >"$B/systemctl" <<'EOF'
#!/bin/sh
case "$1" in
cat) ;;
*) exit 1 ;;
esac
EOF
cat >"$B/ip" <<'EOF'
#!/bin/sh
case "$*" in
"-4 route show default") cat "$FAKE/default" ;;
"-4 route show table all") cat "$FAKE/default" "$FAKE/routes" ;;
esac
EOF
cat >"$B/id" <<'EOF'
#!/bin/sh
cat "$FAKE/uid"
EOF
printf '#!/bin/sh\nexit 0\n' >"$B/curl"
cat >"$B/uname" <<'EOF'
#!/bin/sh
case "$1" in -m) echo x86_64 ;; -r) cat "$FAKE/kernel" ;; *) echo Linux ;; esac
EOF
printf '#!/bin/sh\nprintf "x\\nx 1 1 99999999 1%%%% /\\n"\n' >"$B/df"
printf '#!/bin/sh\necho none\n' >"$B/systemd-detect-virt"
chmod +x "$B"/*

fresh() { # an empty server with Docker
	rm -rf "${D:?}" "$W/opt/con10er" "$W/etc/docker/daemon.json"
	rm -f "$W/net"/* "$W/proc/net"/*
	mkdir -p "$D"
	: >"$D/server"
	: >"$D/containers"
	: >"$D/volumes"
	: >"$D/routes"
	: >"$W/proc/net/if_inet6"
	echo 0 >"$D/uid"
	echo inactive >"$D/swarm"
	echo 6.12.1-amd64 >"$D/kernel"
	echo "default via 192.0.2.1 dev eth0" >"$D/default"
	echo "nameserver 9.9.9.9" >"$W/etc/resolv.conf"
}

run() { # expected status, options...
	want=$1
	shift
	status=0
	PATH="$B:$PATH" FAKE="$D" TMPDIR="$W" CON10ER_ENROLL_TOKEN=c10e_secret sh "$W/cloud-host.sh" "$@" >"$W/out" 2>&1 </dev/null || status=$?
	[ "$status" = "$want" ] || fail "Status $status statt $want: $*"
	if grep -q c10e_secret "$W/out"; then fail "Das Token steht in der Ausgabe"; fi
}
says() { grep -qF -- "$1" "$W/out" || fail "Es fehlt: $1"; }
refuses() { # text: the check stops with this reason, before anything changes
	run 1 --check
	says "$1"
	says "Nichts wurde geändert"
	printf 'ok  %s\n' "$1"
}

# --- an empty server --------------------------------------------------------------------------
fresh
run 1 --check
says "Der Server ist geeignet"
says "Adressbereich 10.200.0.0/14"
echo "10.201.0.0/16 dev eth1 scope link" >"$D/routes"
run 1 --check
says "Adressbereich 10.100.0.0/14"
run 1 --yes
says "Kopiere den ganzen Befehl aus CON10ER"
printf 'ok  leerer Server\n'

# --- servers it must not touch ----------------------------------------------------------------
fresh
echo 1000 >"$D/uid"
refuses "Bitte als root ausführen"
fresh
echo "shop||" >"$D/containers"
refuses "andere Container (shop)"
fresh
echo "daten||" >"$D/volumes"
refuses "andere Volumes (daten)"
fresh
echo active >"$D/swarm"
refuses "Docker Swarm"
fresh
echo abc >"$D/server"
refuses "läuft CON10ER selbst"
fresh
mkdir -p "$W/opt/con10er"
: >"$W/opt/con10er/.env"
refuses "läuft CON10ER selbst"
fresh
echo "  0: 00000000:0947 00000000:0000 0A 00000000:00000000" >"$W/proc/net/tcp"
refuses "Docker ist über das Netz erreichbar"
fresh
echo '{"hosts": ["tcp://0.0.0.0:2375"]}' >"$W/etc/docker/daemon.json"
refuses "Docker ist über das Netz erreichbar"
fresh
echo 5.4.0-1 >"$D/kernel"
refuses "ist zu alt, gVisor"
fresh
: >"$W/net/br-lan"
refuses "br-lan heißt wie ein Netz von Docker"
fresh
echo "default via 192.0.2.1 dev br-lan" >"$D/default"
refuses "Die Firewall würde dich aussperren"
fresh
echo "nameserver 10.0.0.2" >"$W/etc/resolv.conf"
refuses "erlaube ihn mit --allow 10.0.0.2"
run 1 --check --allow 10.0.0.2
says "außer 10.0.0.2"
run 1 --check --allow 169.254.0.0/16
says "Weg zu den Metadaten"

# A cloud host in use: containers and volumes of customers, helpers and the agent are no reason to stop.
fresh
printf '%s\n' "c10t-a-web|tenant|" "con10er-agent||" "probe||cloud" >"$D/containers"
printf '%s\n' "c10t-a-data|tenant|" "con10er-agent||" "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef||" >"$D/volumes"
run 1 --check
says "Der Server ist geeignet"
printf 'ok  Cloud-Host in Betrieb\n'

# --- daemon.json ------------------------------------------------------------------------------
fresh
echo '{ kaputt' >"$W/etc/docker/daemon.json"
refuses "kein gültiges JSON"
echo '{"dns": ["10.0.0.2"]}' >"$W/etc/docker/daemon.json"
refuses "Der DNS-Server 10.0.0.2 ist intern"
echo '{"iptables": false}' >"$W/etc/docker/daemon.json"
refuses "iptables steht auf false"
echo '{"default-address-pools": [{"base": "10.9.0.0/20", "size": 24}]}' >"$W/etc/docker/daemon.json"
refuses "reicht nur für 16 Netze"
echo '{"runtimes": {"runsc": {"path": "/gibt/es/nicht"}}}' >"$W/etc/docker/daemon.json"
refuses "dort liegt kein Programm"

echo '{"registry-mirrors": ["https://mirror.example.com"], "log-opts": {"labels": "x"}, "live-restore": false}' >"$W/etc/docker/daemon.json"
cp "$W/etc/docker/daemon.json" "$W/before"
run 1 --check
says "ergänzen (runtimes, default-address-pools, dns, log-opts)"
says "live-restore ist aus"
cmp -s "$W/before" "$W/etc/docker/daemon.json" || fail "--check hat daemon.json geändert"
printf 'ok  daemon.json ergänzen\n'

# --- arguments --------------------------------------------------------------------------------
# shellcheck disable=SC2016 # must not be expanded
for bad in "--server ftp://x" '--server https://x$(id)' "--allow 10.0.0" "--pool 8.8.0.0/14" "--pool 10.0.0.0/20" "--swap 0" "--nope"; do
	# shellcheck disable=SC2086 # option and value
	run 1 $bad
	says "Fehler: "
done
printf 'ok  Optionen\n'

# --- the firewall script ----------------------------------------------------------------------
sed -n '/^write_firewall()/,/^EOF$/p' "$root/scripts/cloud-host.sh" | sed '1,2d;$d' >"$W/firewall.sh"
grep -q '^jumps iptables$' "$W/firewall.sh" || fail "Das Firewall-Skript wurde nicht gefunden"
sh -n "$W/firewall.sh"
if command -v shellcheck >/dev/null; then shellcheck --shell=sh "$W/firewall.sh"; fi
printf 'ok  Firewall-Skript\nAlles in Ordnung.\n'
