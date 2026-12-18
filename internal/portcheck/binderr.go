package portcheck

import (
	"regexp"
	"strconv"
	"strings"
)

// BindError is a failed port binding reported by the engine.
type BindError struct {
	// Port and Protocol name the port when the message does (0 / "").
	Port     int
	Protocol string
	// Kind is HolderProcess (address in use), HolderContainer (allocated
	// by another container) or HolderDenied (not allowed).
	Kind    string
	Message string
}

var (
	// Docker 28+: failed to bind host port 0.0.0.0:53/udp: address already in use
	// Docker 28+: failed to bind host port for 0.0.0.0:53:172.17.0.2:53/tcp: address already in use
	reHostPort = regexp.MustCompile(`host port (?:for )?\[?[0-9a-fA-F.:]*?\]?:(\d{1,5})(?::\S*?)?(?:/(tcp|udp|sctp))?:\s`)
	// Older Docker and Podman: listen tcp4 0.0.0.0:53: bind: address already in use
	reListen = regexp.MustCompile(`listen (tcp|udp)[46]? \S*?:(\d{1,5}): bind`)
	// Another container: Bind for 0.0.0.0:8080 failed: port is already allocated
	reBindFor = regexp.MustCompile(`Bind for \S*?:(\d{1,5}) failed`)
	// Rootless engines: cannot expose privileged port 53
	rePrivileged = regexp.MustCompile(`privileged port (\d{1,5})`)
)

// ParseBindError recognises the messages of Docker and Podman when a host
// port cannot be bound. ok is false for every other error.
func ParseBindError(msg string) (BindError, bool) {
	low := strings.ToLower(msg)
	be := BindError{Message: cleanMessage(msg)}
	switch {
	case strings.Contains(low, "port is already allocated"):
		be.Kind = HolderContainer
	case strings.Contains(low, "address already in use"):
		be.Kind = HolderProcess
	case strings.Contains(low, "privileged port") || strings.Contains(low, "bind: permission denied") ||
		strings.Contains(low, "bind: operation not permitted"):
		be.Kind = HolderDenied
	default:
		return be, false
	}
	if m := reHostPort.FindStringSubmatch(msg); m != nil {
		be.Port, _ = strconv.Atoi(m[1])
		be.Protocol = m[2]
	} else if m := reListen.FindStringSubmatch(msg); m != nil {
		be.Port, _ = strconv.Atoi(m[2])
		be.Protocol = m[1]
	} else if m := reBindFor.FindStringSubmatch(msg); m != nil {
		be.Port, _ = strconv.Atoi(m[1])
	} else if m := rePrivileged.FindStringSubmatch(msg); m != nil {
		be.Port, _ = strconv.Atoi(m[1])
	}
	return be, true
}

// match returns the index of the binding the error names, or -1 when it
// names none or more than one could be meant.
func (be BindError) match(bs []Binding) int {
	if be.Port == 0 {
		return -1
	}
	found := -1
	for i, b := range bs {
		if b.Port != be.Port || (be.Protocol != "" && b.Protocol != be.Protocol) {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = i
	}
	return found
}

// cleanMessage keeps the part of the engine message that explains the
// binding (without the endpoint IDs of "driver failed programming …").
func cleanMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	for _, key := range []string{"failed to bind host port", "Error starting userland proxy:", "Bind for", "cannot expose", "rootlessport"} {
		if i := strings.Index(msg, key); i >= 0 {
			return strings.TrimSpace(msg[i:])
		}
	}
	if i := strings.LastIndex(msg, "): "); i >= 0 && i+3 < len(msg) {
		return msg[i+3:]
	}
	return msg
}
