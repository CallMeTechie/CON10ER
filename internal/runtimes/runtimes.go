// Package runtimes describes the container runtimes CON10ER manages and the
// connections it reaches them over.
//
// An environment has two independent properties:
//
//   - Runtime: the platform behind the API (Docker Engine, Podman, later Docker
//     Swarm and Kubernetes). Docker and Podman speak the Docker Engine API, so
//     everything above package docker treats them alike; the differences are
//     listed by Capabilities.
//   - Connection: how the server reaches it (a Unix socket on this server, the
//     agent tunnel, Docker TCP with TLS, later a kubeconfig or a service account
//     token).
//
// Extension points for later runtimes (M21 Swarm, M22 Kubernetes):
//
//   - add the Runtime and Connection constants here and their features in
//     Capabilities; the UI gates its pages on the feature list of an
//     environment, so a runtime without containers simply hides those pages;
//   - Docker-API runtimes (Swarm, since M21) reuse the Dialer of their
//     connection; a swarm is chosen when the environment is added and checked
//     through Probe.SwarmManager (Info Swarm.ControlAvailable);
//   - runtimes with another API (Kubernetes) implement Prober for the connection
//     test and register their own client next to docker.Registry.
package runtimes

import (
	"context"
	"slices"
	"strings"
)

// Runtime is the container platform of an environment.
type Runtime string

// Known runtimes.
const (
	Docker     Runtime = "docker"
	Podman     Runtime = "podman"
	Swarm      Runtime = "swarm"
	Kubernetes Runtime = "kubernetes"
)

// All lists the runtimes in display order.
var All = []Runtime{Docker, Podman, Swarm, Kubernetes}

// Valid reports whether r is a known runtime.
func (r Runtime) Valid() bool { return slices.Contains(All, r) }

// DockerAPI reports whether the runtime is reached through the Docker Engine API.
func (r Runtime) DockerAPI() bool { return r == Docker || r == Podman || r == Swarm }

// Implemented reports whether environments of this runtime can be added yet.
// Kubernetes (M22) is added through its own API (POST /kubernetes-environments).
func (r Runtime) Implemented() bool {
	return r == Docker || r == Podman || r == Swarm || r == Kubernetes
}

// Connection is how the server reaches an environment.
type Connection string

// Known connections.
const (
	// Socket is a Unix socket on the machine the server runs on.
	Socket Connection = "socket"
	// Agent is the outbound tunnel of a con10er-agent.
	Agent Connection = "agent"
	// TCPTLS is a direct Docker API connection over TCP with mutual TLS.
	TCPTLS Connection = "tcp-tls"
	// Kubeconfig and Token are reserved for Kubernetes (M22).
	Kubeconfig Connection = "kubeconfig"
	Token      Connection = "token"
)

// Feature is something the UI and the API offer on an environment.
type Feature string

// Features. The UI shows a hint instead of the page or button when an
// environment lacks one.
const (
	FeatureContainers Feature = "containers" // containers, images, networks, volumes, logs, exec
	FeatureStacks     Feature = "stacks"     // docker compose
	FeatureFiles      Feature = "files"      // file browser (helper containers)
	FeatureBackups    Feature = "backups"    // restic backups (helper containers)
	FeatureScans      Feature = "scans"      // vulnerability scans (scanner container with the engine socket)
	FeatureHostStats  Feature = "host_stats" // CPU, memory and disk of the machine
	FeatureHostShell  Feature = "host_shell" // host terminal
	FeatureSwarm      Feature = "swarm"      // nodes, services, swarm stacks, configs and secrets (M21)
)

// Capabilities returns the features of a runtime reached over a connection.
//
//   - Docker and Podman offer everything their connection allows.
//   - Without an agent (TCP) there is nothing on the machine that could read its
//     load or open a shell, so host statistics and the host terminal are missing;
//     files and backups work through helper containers on that engine.
//   - A socket on this server reads the statistics of this machine.
//   - Swarm (M21) has its own pages for nodes, services, stacks, configs and
//     secrets; the containers of the manager the connection reaches stay
//     visible (logs of a task, details). Backups, files and scans stay with
//     Docker and Podman in 0.2.0, and so do compose stacks: stacks on a swarm
//     are deployed with docker stack deploy.
//   - Kubernetes starts with its own pages (M22).
func Capabilities(r Runtime, c Connection) []Feature {
	var out []Feature
	switch r {
	case Docker, Podman:
		out = append(out, FeatureContainers, FeatureStacks, FeatureFiles, FeatureBackups, FeatureScans)
	case Swarm:
		out = append(out, FeatureContainers, FeatureSwarm)
	case Kubernetes:
	}
	switch c {
	case Socket:
		if r.DockerAPI() {
			out = append(out, FeatureHostStats)
		}
	case Agent:
		out = append(out, FeatureHostStats, FeatureHostShell)
	case TCPTLS, Kubeconfig, Token:
	}
	return out
}

// Has reports whether features contains f.
func Has(features []Feature, f Feature) bool { return slices.Contains(features, f) }

// Component is one entry of the "Components" list of a /version response.
type Component struct {
	Name    string
	Version string
}

// DetectFromVersion tells Docker and Podman apart from the answer of the
// Docker-compatible /version endpoint and returns the engine version. Podman's
// compatibility API names its main component "Podman Engine" and its platform
// "linux/<arch>/<distro>"; Docker names it "Engine" and its platform "Docker
// Engine - Community" or similar.
func DetectFromVersion(platform, version string, components []Component) (Runtime, string) {
	for _, c := range components {
		if strings.EqualFold(strings.TrimSpace(c.Name), "Podman Engine") {
			v := c.Version
			if v == "" {
				v = version
			}
			return Podman, v
		}
	}
	if strings.Contains(strings.ToLower(platform), "podman") {
		return Podman, version
	}
	return Docker, version
}

// Probe is the result of a connection test.
type Probe struct {
	Runtime        Runtime
	Version        string // engine version
	APIVersion     string
	OS             string
	Architecture   string
	Hostname       string
	Containers     int
	RunningCount   int
	ComposeWarning string // set when docker compose is known not to work with this engine
	// SwarmManager is set when the engine is a manager of an active swarm
	// (Info Swarm.ControlAvailable); SwarmNodes is the number of nodes then.
	SwarmManager bool
	SwarmNodes   int
}

// Prober tests a connection before an environment is created. Docker-API
// connections implement it in package server through the Docker client; a
// Kubernetes connection (M22) brings its own.
type Prober interface {
	Probe(ctx context.Context) (Probe, error)
}

// MinPodmanVersion is the oldest Podman whose Docker-compatible API works with
// docker compose v2 and the helper containers of CON10ER.
const MinPodmanVersion = "4.1.0"

// OlderThan reports whether dotted version a is older than b. Unreadable
// versions are never older.
func OlderThan(a, b string) bool {
	pa, pb := parseVersion(a), parseVersion(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func parseVersion(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	out := make([]int, 3)
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return nil
	}
	for i, p := range parts {
		n, digits := 0, 0
		for _, ch := range p {
			if ch < '0' || ch > '9' {
				break
			}
			n = n*10 + int(ch-'0')
			digits++
		}
		if digits == 0 {
			return nil
		}
		out[i] = n
	}
	return out
}
