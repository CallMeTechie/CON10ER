#!/bin/sh
# Smoke test of the Dev-Box image (images/dev-box): scripts/test-dev-box.sh <image>
#
# Runs one container without a network, so the result does not depend on other
# servers: it has to start anyway, land in the right account, let in keys only
# and stop in time. Removes the container and its volumes at the end.
set -eu
image=$1
name=con10er-dev-box-test-$$

cleanup() {
	status=$?
	trap - EXIT INT TERM
	[ "$status" = 0 ] || docker logs "$name" 2>&1 | tail -n 40
	docker rm -f -v "$name" >/dev/null 2>&1 || true
	exit "$status"
}
trap cleanup EXIT INT TERM

box() { docker exec "$name" "$@"; }
# until_true waits up to 20 seconds for a command in the container.
until_true() {
	for _ in $(seq 1 20); do
		if box sh -c "$1" >/dev/null 2>&1; then return 0; fi
		sleep 1
	done
	echo "FAILED: $1" >&2
	return 1
}
is() {
	if [ "$2" != "$3" ]; then
		echo "FAILED: $1: got '$2', expected '$3'" >&2
		exit 1
	fi
	echo "ok: $1"
}

# Without internet and without GateControl, also without NET_ADMIN.
docker run -d --name "$name" --network none --hostname dev-box --add-host dev-box:127.0.0.1 -e LANG=de_DE.UTF-8 -e TZ=Europe/Berlin "$image" >/dev/null
until_true 'test -e /run/dev-box/alive'
is "terminal user" "$(box id -un)" dev
is "terminal folder" "$(box pwd)" /home/dev/projects
is "sudo" "$(box sudo -n id -u)" 0
is "time zone" "$(box date +%Z | cut -c1-2)" CE
box sh -c 'git --version && gh --version && node --version && npm --version && python3 --version && rg --version && tmux -V && gatecontrol-agent --version' >/dev/null
echo "ok: tools"
is "machine id is not in the image" "$(docker run --rm --entrypoint sh "$image" -c 'cat /etc/machine-id /etc/ssh/ssh_host_* 2>/dev/null | wc -c')" 0
is "Claude Code is not in the image" "$(docker run --rm --entrypoint sh "$image" -c 'command -v claude | wc -l')" 0
is "no sshd without a key" "$(box pgrep -c sshd || true)" 0

# sshd starts with the first key and takes nothing else.
box sh -c 'umask 077; mkdir -p ~/.ssh; ssh-keygen -q -t ed25519 -N "" -f /tmp/key; cat /tmp/key.pub >~/.ssh/authorized_keys'
until_true 'ss -tln | grep -q ":22 "'
login="ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o IdentitiesOnly=yes"
# shellcheck disable=SC2086 # words of one command
is "login with a key" "$(box $login -i /tmp/key dev@127.0.0.1 id -un)" dev
# shellcheck disable=SC2086
is "login without a key" "$(box $login dev@127.0.0.1 id -un 2>&1 | grep -c 'Permission denied (publickey)')" 1
box sudo sh -c 'mkdir -p /root/.ssh; cat /tmp/key.pub >/root/.ssh/authorized_keys'
# shellcheck disable=SC2086
is "login as root" "$(box $login -i /tmp/key root@127.0.0.1 id -un 2>&1 | grep -c 'Permission denied (publickey)')" 1

# shellcheck disable=SC2016 # for the shell in the container
until_true '[ $(($(date +%s) - $(stat -c %Y /run/dev-box/alive))) -lt 10 ]'
docker logs "$name" 2>&1 | grep -q 'ließ sich nicht installieren'
echo "ok: says that there is no internet"

# An open terminal and tmux must not delay the stop until Docker kills.
box tmux new-session -d 'sleep 1000'
docker exec -d -t "$name" bash
start=$(date +%s)
docker stop "$name" >/dev/null
is "stops by itself" "$(docker inspect --format '{{.State.ExitCode}}' "$name")" 0
[ $(($(date +%s) - start)) -lt 9 ]
echo "ok: stop"
