#!/bin/sh
# Runs the tests that keep the customers of CON10ER Cloud apart on a real
# Docker host: scripts/test-cloud-docker.sh [dir]
#
# Needs root. Starts two Docker daemons with userns-remap next to one that may
# be running, each with its own directory, socket and bridge, and removes all
# of it at the end: the second is where stacks move to. Images come from
# CLOUD_TEST_MIRROR. CLOUD_TEST_ONLY=move runs only the tests of moving.
set -eu
dir=${1:-$(mktemp -d)}
mirror=${CLOUD_TEST_MIRROR:-mirror.gcr.io}
# name:bridge:first two numbers of the default bridge:of the networks
hosts="one:c10cloud0:10.230:10.231 two:c10cloud1:10.232:10.233"
mkdir -p "$dir"
# The daemon's remapped users have to get through to their data below it;
# mktemp allows root alone. The socket stays with root.
chmod 711 "$dir"

cleanup() {
	status=$?
	trap - EXIT INT TERM
	for h in $hosts; do
		IFS=: read -r name bridge net pool <<-EOF
			$h
		EOF
		if [ -f "$dir/$name/pid" ]; then
			kill "$(cat "$dir/$name/pid")" 2>/dev/null || true
			for _ in $(seq 1 30); do
				[ -f "$dir/$name/pid" ] || break
				sleep 1
			done
		fi
		umount "$dir/$name/data"/*.* 2>/dev/null || true # its own bind mount
		[ "$status" = 0 ] || tail -n 40 "$dir/$name/dockerd.log" || true
		iptables -D DOCKER-USER -i "$bridge" -d 169.254.169.254 -j DROP 2>/dev/null || true
		ip link del "$bridge" 2>/dev/null || true
		# What the daemon leaves behind for its bridge.
		for table in filter nat; do
			iptables -t "$table" -S | grep -E "$bridge|$net\.|$pool\." | sed 's/^-A/-D/' | while read -r rule; do
				# shellcheck disable=SC2086 # words of one rule
				iptables -t "$table" $rule 2>/dev/null || true
			done
		done
	done
	rm -rf "$dir"
	exit "$status"
}
trap cleanup EXIT INT TERM

for h in $hosts; do
	IFS=: read -r name bridge net pool <<-EOF
		$h
	EOF
	d=$dir/$name
	mkdir -p "$d"
	chmod 711 "$d"
	ip link add "$bridge" type bridge
	ip addr add "$net.0.1/24" dev "$bridge"
	ip link set "$bridge" up
	cat >"$d/daemon.json" <<-EOF
		{
		  "default-address-pools": [{"base": "$pool.0.0/16", "size": 24}],
		  "registry-mirrors": ["https://$mirror"]
		}
	EOF
	dockerd --config-file "$d/daemon.json" --data-root "$d/data" --exec-root "$d/exec" --pidfile "$d/pid" \
		-H "unix://$d/docker.sock" --group root --userns-remap=default --bridge="$bridge" >"$d/dockerd.log" 2>&1 &
	for _ in $(seq 1 60); do
		docker -H "unix://$d/docker.sock" info >/dev/null 2>&1 && break
		sleep 1
	done
	docker -H "unix://$d/docker.sock" info --format '{{.ServerVersion}} {{.SecurityOptions}}' | grep userns
	# Hosts that let containers reach the metadata service are not accepted.
	iptables -I DOCKER-USER -i "$bridge" -d 169.254.169.254 -j DROP
done

sock=$dir/one/docker.sock
export CON10ER_TEST_CLOUD_SOCKET2="$dir/two/docker.sock"
export CON10ER_TEST_CLOUD_SOCKET="$sock" CON10ER_TEST_CLOUD_GATEWAY=10.230.0.1
export CON10ER_TEST_CLOUD_ALPINE="$mirror/library/alpine:3.22" CON10ER_TEST_CLOUD_WHOAMI="$mirror/traefik/whoami:latest"
export CON10ER_TEST_CLOUD_RESTIC="${CLOUD_TEST_RESTIC:-ghcr.io/restic/restic:0.18.1}"
export CON10ER_TEST_CLOUDPROXY_SOCKET="$sock" CON10ER_TEST_CLOUDPROXY_IMAGE="$mirror/library/alpine:3.22"
if [ "${CLOUD_TEST_ONLY:-}" != move ]; then
	go test -count=1 -timeout 20m -v -run '^TestCompose' ./internal/cloudproxy
	go test -count=1 -timeout 20m -v -run '^TestCloudWithDocker' ./internal/server
fi
go test -count=1 -timeout 20m -v -run '^TestCloudMoveWithDocker' ./internal/server
