#!/bin/sh
# Runs the tests that keep the customers of CON10ER Cloud apart on a real
# Docker host: scripts/test-cloud-docker.sh [dir]
#
# Needs root. Starts a second Docker daemon with userns-remap next to one that
# may be running, with its own directory, socket and bridge, and removes all
# of it at the end. Images come from CLOUD_TEST_MIRROR.
set -eu
dir=${1:-$(mktemp -d)}
bridge=c10cloud0
gateway=10.230.0.1
mirror=${CLOUD_TEST_MIRROR:-mirror.gcr.io}
sock=$dir/docker.sock
mkdir -p "$dir"
# The daemon's remapped users have to get through to their data below it;
# mktemp allows root alone. The socket stays with root.
chmod 711 "$dir"

cleanup() {
	status=$?
	trap - EXIT INT TERM
	if [ -f "$dir/pid" ]; then
		kill "$(cat "$dir/pid")" 2>/dev/null || true
		for _ in $(seq 1 30); do
			[ -f "$dir/pid" ] || break
			sleep 1
		done
	fi
	[ "$status" = 0 ] || tail -n 40 "$dir/dockerd.log" || true
	iptables -D DOCKER-USER -i "$bridge" -d 169.254.169.254 -j DROP 2>/dev/null || true
	ip link del "$bridge" 2>/dev/null || true
	# What the daemon leaves behind for its bridge.
	for table in filter nat; do
		iptables -t "$table" -S | grep -E "$bridge|10\.23[01]\." | sed 's/^-A/-D/' | while read -r rule; do
			# shellcheck disable=SC2086 # words of one rule
			iptables -t "$table" $rule 2>/dev/null || true
		done
	done
	rm -rf "$dir"
	exit "$status"
}
trap cleanup EXIT INT TERM

ip link add "$bridge" type bridge
ip addr add "$gateway/24" dev "$bridge"
ip link set "$bridge" up
cat >"$dir/daemon.json" <<EOF
{
  "default-address-pools": [{"base": "10.231.0.0/16", "size": 24}],
  "registry-mirrors": ["https://$mirror"]
}
EOF
dockerd --config-file "$dir/daemon.json" --data-root "$dir/data" --exec-root "$dir/exec" --pidfile "$dir/pid" \
	-H "unix://$sock" --group root --userns-remap=default --bridge="$bridge" >"$dir/dockerd.log" 2>&1 &
for _ in $(seq 1 60); do
	docker -H "unix://$sock" info >/dev/null 2>&1 && break
	sleep 1
done
docker -H "unix://$sock" info --format '{{.ServerVersion}} {{.SecurityOptions}}' | grep userns
# Hosts that let containers reach the metadata service are not accepted.
iptables -I DOCKER-USER -i "$bridge" -d 169.254.169.254 -j DROP

export CON10ER_TEST_CLOUD_SOCKET="$sock" CON10ER_TEST_CLOUD_GATEWAY="$gateway"
export CON10ER_TEST_CLOUD_ALPINE="$mirror/library/alpine:3.22" CON10ER_TEST_CLOUD_WHOAMI="$mirror/traefik/whoami:latest"
export CON10ER_TEST_CLOUD_RESTIC="${CLOUD_TEST_RESTIC:-ghcr.io/restic/restic:0.18.1}"
export CON10ER_TEST_CLOUDPROXY_SOCKET="$sock" CON10ER_TEST_CLOUDPROXY_IMAGE="$mirror/library/alpine:3.22"
go test -count=1 -timeout 20m -v -run '^TestCompose' ./internal/cloudproxy
go test -count=1 -timeout 20m -v -run '^TestCloudWithDocker' ./internal/server
