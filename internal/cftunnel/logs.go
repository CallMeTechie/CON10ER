package cftunnel

import (
	"bufio"
	"encoding/json"
	"io"
	"slices"
	"sort"
	"strings"
	"time"
)

// Connection is one connection of cloudflared to a Cloudflare data centre.
type Connection struct {
	Index    int
	ID       string
	Location string
	IP       string
	Protocol string
	Since    time.Time
}

// IngressRule is one public hostname of the tunnel's configuration.
type IngressRule struct {
	Hostname string `json:"hostname"`
	Path     string `json:"path,omitempty"`
	Service  string `json:"service"`
}

// Report is what the cloudflared output says about the tunnel.
type Report struct {
	TunnelID string
	// Connections are the registered connections (usually four, in two
	// data centres).
	Connections []Connection
	// Ingress is the last configuration received from Cloudflare (only
	// for tunnels managed in the dashboard or by the API); HasConfig tells
	// an empty configuration from none received.
	Ingress       []IngressRule
	HasConfig     bool
	ConfigVersion int
	LastError     string
	LastErrorAt   time.Time
}

type logLine struct {
	Level     string          `json:"level"`
	Message   string          `json:"message"`
	Time      time.Time       `json:"time"`
	Error     string          `json:"error"`
	ConnIndex *int            `json:"connIndex"`
	Conn      string          `json:"connection"`
	IP        string          `json:"ip"`
	Location  string          `json:"location"`
	Protocol  string          `json:"protocol"`
	TunnelID  string          `json:"tunnelID"`
	Config    string          `json:"config"`
	Version   json.RawMessage `json:"version"`
}

// noise are error lines that explain an error printed just before.
func noise(msg string) bool {
	return msg == "" || strings.HasPrefix(msg, " ") || strings.HasPrefix(msg, "Please try the following") ||
		strings.HasPrefix(msg, "See '") || strings.HasPrefix(msg, "Incorrect Usage")
}

// ParseLogs reads the output of cloudflared run with --output json. Lines
// that are not JSON (cloudflared prints a bad token in plain text before
// exiting) count as errors.
func ParseLogs(r io.Reader) Report {
	var rep Report
	conns := map[int]Connection{}
	lastRegistered := time.Time{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "{") {
			if !noise(line) {
				rep.LastError, rep.LastErrorAt = line, time.Time{}
			}
			continue
		}
		var l logLine
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			continue
		}
		switch {
		case l.Message == "Starting tunnel":
			// A (re)start: earlier connections are gone.
			conns = map[int]Connection{}
			if l.TunnelID != "" {
				rep.TunnelID = l.TunnelID
			}
		case l.Message == "Registered tunnel connection" && l.ConnIndex != nil:
			conns[*l.ConnIndex] = Connection{Index: *l.ConnIndex, ID: l.Conn, Location: l.Location, IP: l.IP, Protocol: l.Protocol, Since: l.Time}
			lastRegistered = l.Time
		case l.ConnIndex != nil && (l.Message == "Unregistered tunnel connection" || l.Message == "Connection terminated" ||
			strings.HasPrefix(l.Message, "Lost connection") || l.Message == "Serve tunnel error" ||
			strings.HasPrefix(l.Message, "Retrying connection")):
			delete(conns, *l.ConnIndex)
		case l.Message == "Updated to new configuration":
			var cfg struct {
				Ingress []IngressRule `json:"ingress"`
			}
			if err := json.Unmarshal([]byte(l.Config), &cfg); err == nil {
				rep.Ingress, rep.HasConfig = nil, true
				for _, in := range cfg.Ingress {
					if in.Hostname != "" {
						rep.Ingress = append(rep.Ingress, in)
					}
				}
				var v int
				if json.Unmarshal(l.Version, &v) == nil {
					rep.ConfigVersion = v
				}
			}
		}
		if (l.Level == "error" || l.Level == "fatal") && !noise(l.Message) {
			msg := l.Message
			if l.Error != "" && !strings.Contains(msg, l.Error) {
				msg += ": " + l.Error
			}
			rep.LastError, rep.LastErrorAt = msg, l.Time
		}
	}
	for _, c := range conns {
		rep.Connections = append(rep.Connections, c)
	}
	sort.Slice(rep.Connections, func(i, j int) bool { return rep.Connections[i].Index < rep.Connections[j].Index })
	// An error before the last successful registration is history.
	if len(rep.Connections) > 0 && !rep.LastErrorAt.IsZero() && rep.LastErrorAt.Before(lastRegistered) {
		rep.LastError, rep.LastErrorAt = "", time.Time{}
	}
	return rep
}

// Locations returns the data centres of the connections (e.g. fra06,
// ams02), each once.
func (r Report) Locations() []string {
	var out []string
	for _, c := range r.Connections {
		if c.Location != "" && !slices.Contains(out, c.Location) {
			out = append(out, c.Location)
		}
	}
	return out
}

// Routed returns the ingress rule that serves host (nil if none).
func (r Report) Routed(host string) *IngressRule {
	for i, in := range r.Ingress {
		if Covers(in.Hostname, host) {
			return &r.Ingress[i]
		}
	}
	return nil
}
