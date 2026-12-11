package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/pki"
	"github.com/callmetechie/con10er/internal/store"
)

func TestAgentTunnel(t *testing.T) {
	if _, err := os.Stat(dockerSock); err != nil {
		t.Skip("no docker socket")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(ctx, config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	ca, err := pki.LoadOrCreateCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := docker.NewRegistry()
	defer reg.Close()
	hub := NewHub(db, ca, reg, log)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /agent/v1/enroll", hub.HandleEnroll)
	mux.HandleFunc("GET /agent/v1/connect", hub.HandleConnect)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	if err := db.CreateEnvironment(ctx, store.Environment{ID: "e1", Name: "edge", Kind: store.EnvironmentAgent, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := hub.Register("e1"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetEnrollToken(ctx, "e1", HashEnrollToken("tok"), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := agent.Config{ServerURL: srv.URL, DataDir: dir, DockerHost: "unix://" + dockerSock, Logger: log, ReconnectBase: 50 * time.Millisecond}
	if _, err := agent.Enroll(ctx, cfg, "tok", "sha256:00"); err == nil {
		t.Fatal("wrong fingerprint accepted")
	}
	if err := db.SetEnrollToken(ctx, "e1", HashEnrollToken("tok"), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	envID, err := agent.Enroll(ctx, cfg, "tok", ca.Fingerprint())
	if err != nil || envID != "e1" {
		t.Fatalf("enroll: %v %s", err, envID)
	}
	if _, err := agent.Enroll(ctx, cfg, "tok", ""); err == nil {
		t.Fatal("token reused")
	}
	a, err := agent.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = a.Run(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for !hub.Online("e1") {
		if time.Now().After(deadline) {
			t.Fatal("agent did not connect")
		}
		time.Sleep(20 * time.Millisecond)
	}
	c, err := reg.Get("e1")
	if err != nil {
		t.Fatal(err)
	}
	if err := docker.Ping(ctx, c); err != nil {
		t.Fatalf("ping over tunnel: %v", err)
	}
	if _, err := c.ContainerList(ctx, client.ContainerListOptions{All: true}); err != nil {
		t.Fatalf("list over tunnel: %v", err)
	}
	// Not on the allowlist.
	if _, err := c.SwarmGetUnlockKey(ctx); err == nil {
		t.Fatal("swarm unlock key call passed the allowlist")
	}
	sockHost, err := hub.DockerHostFor("e1", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sc, err := client.New(client.WithHost(sockHost))
	if err != nil {
		t.Fatal(err)
	}
	if err := docker.Ping(ctx, sc); err != nil {
		t.Fatalf("ping over agent socket: %v", err)
	}
	_ = sc.Close()
	hub.CloseSockets()
	st, err := hub.HostStats(ctx, "e1")
	if err != nil || st.MemoryTotalBytes == 0 {
		t.Fatalf("host stats: %+v %v", st, err)
	}
	e, _ := db.GetEnvironment(ctx, "e1")
	if e.LastSeenAt == nil || e.AgentVersion == "" {
		t.Fatalf("agent not recorded: %+v", e)
	}
	// A revoked certificate (serial changed) is refused on reconnect.
	if err := db.SetAgentCertificate(ctx, "e1", "revoked", time.Now()); err != nil {
		t.Fatal(err)
	}
	hub.Disconnect("e1")
	time.Sleep(300 * time.Millisecond)
	if hub.Online("e1") {
		t.Fatal("revoked agent reconnected")
	}
}

func TestAllowlist(t *testing.T) {
	ok := map[string]bool{
		"GET /v1.47/containers/json":           true,
		"POST /containers/abc/start":           true,
		"DELETE /v1.51/containers/abc":         true,
		"POST /exec/123/start":                 true,
		"GET /_ping":                           true,
		"GET /swarm":                           true, // Swarm environments (M21)
		"POST /swarm/leave":                    false,
		"POST /plugins/pull":                   false,
		"GET /secrets":                         true,
		"GET /containers/../swarm":             false,
		"POST /v1.47/containers/x/../../swarm": false,
	}
	for k, want := range ok {
		var m, p string
		for i := range k {
			if k[i] == ' ' {
				m, p = k[:i], k[i+1:]
				break
			}
		}
		if got := agent.Allowed(m, p); got != want {
			t.Errorf("%s: got %v want %v", k, got, want)
		}
	}
}
