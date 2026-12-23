# shellcheck shell=bash
# Read by /etc/bash.bashrc: what to do next, in every new terminal of dev.
unset GATECONTROL_CODE # used once at the start
if [ "$(id -un)" = dev ]; then
	(
		# shellcheck source=images/dev-box/rootfs/usr/local/lib/dev-box/common.sh
		. /usr/local/lib/dev-box/common.sh
		if [ ! -x ~/.local/bin/claude ]; then
			text "Claude Code wird noch installiert oder es fehlt das Internet. Stand: das Log des Containers." \
				"Claude Code is still being installed, or there is no internet. See the log of the container."
		elif [ ! -e ~/.claude/.credentials.json ] && [ -z "${ANTHROPIC_API_KEY:-}" ]; then
			text "Claude Code ist bereit: Gib claude ein und melde dich an." "Claude Code is ready: type claude and sign in."
		fi
		if [ -e /run/dev-box/gatecontrol-hint ]; then
			text "GateControl ist nicht verbunden. Neuen Geräte-Code erzeugen, dann: gatecontrol-connect <code>" \
				"GateControl is not connected. Create a new device code, then: gatecontrol-connect <code>"
		fi
	)
fi
