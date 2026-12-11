package server

import "testing"

func TestAgentRuntime(t *testing.T) {
	for _, c := range []struct{ stored, detected, want string }{
		{"podman", "docker", "podman"},
		{"swarm", "docker", "swarm"},
		{"docker", "swarm", "swarm"},
		{"docker", "unknown", "docker"},
		{"", "unknown", "unknown"},
		{"", "docker", "docker"},
	} {
		if got := agentRuntime(c.stored, c.detected); got != c.want {
			t.Errorf("agentRuntime(%q, %q) = %q, want %q", c.stored, c.detected, got, c.want)
		}
	}
}
