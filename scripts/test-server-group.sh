#!/bin/sh
# Runs one of several groups of the tests in internal/server, so that CI can
# run them in parallel jobs: scripts/test-server-group.sh <group> <groups>
set -eu
group=$1
groups=$2
list=$(go test -race -list '^(Test|Fuzz|Example)' ./internal/server)
names=$(printf '%s\n' "$list" | grep -E '^(Test|Fuzz|Example)' |
	awk -v g="$group" -v n="$groups" 'NR % n == g % n' | paste -sd '|' -)
if [ -z "$names" ]; then
	echo "no tests in group $group of $groups" >&2
	exit 1
fi
printf 'Group %s of %s: %s\n' "$group" "$groups" "$names"
go test -race -timeout 25m -run "^($names)\$" ./internal/server
