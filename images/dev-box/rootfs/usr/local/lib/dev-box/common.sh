# shellcheck shell=bash
# Shared by dev-box-init, gatecontrol-connect and the welcome text.

# text prints the German or the English version, as LANG says.
text() {
	case "${LANG:-}" in
	de*) printf '%s\n' "$1" ;;
	*) printf '%s\n' "$2" ;;
	esac
}

# net_admin tells whether the container may manage its network: bit 12 of the
# capabilities a process of the container can have at most.
net_admin() {
	local bounding
	bounding=$(sed -n 's/^CapBnd:\s*//p' /proc/self/status)
	(((16#$bounding >> 12) & 1))
}
