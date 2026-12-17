// Command con10er-agent runs on each Docker host and connects to the server.
//
// It enrolls once with a one-time token (CON10ER_ENROLL_TOKEN), keeps its
// client certificate in CON10ER_AGENT_DATA_DIR and then holds an outbound
// tunnel to the server open. No port has to be opened on the host.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/logging"
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == selfupdate.HelperCommand {
		os.Exit(selfupdate.RunHelper(os.Args[2:], os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == agent.KubeProxyCommand {
		os.Exit(runKubeProxy())
	}
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("con10er-agent", version.String())
		return
	}

	var level slog.Level
	_ = level.UnmarshalText([]byte(env("CON10ER_LOG_LEVEL", "info")))
	log := logging.New(os.Stderr, env("CON10ER_LOG_FORMAT", "json"), &level)
	if err := run(log); err != nil {
		log.Error("agent stopped", "error", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hostShell, _ := strconv.ParseBool(env("CON10ER_AGENT_HOST_SHELL", "false"))
	denyPrivileged, _ := strconv.ParseBool(env("CON10ER_AGENT_DENY_PRIVILEGED", "false"))
	cfg := agent.Config{
		DataDir:    env("CON10ER_AGENT_DATA_DIR", "/var/lib/con10er-agent"),
		DockerHost: env("CON10ER_DOCKER_HOST", agent.DefaultDockerHost(os.Getenv("XDG_RUNTIME_DIR"))),
		ProcDir:    env("CON10ER_PROC_DIR", "/proc"),
		DiskPath:   env("CON10ER_DISK_PATH", "/"),
		HostShell:  hostShell,
		Logger:     log,

		HostShellImage: env("CON10ER_AGENT_HOST_SHELL_IMAGE", agent.DefaultHostShellImage),
		HostShellUser:  env("CON10ER_AGENT_HOST_SHELL_USER", agent.DefaultHostShellUser),
		DenyPrivileged: denyPrivileged,
	}
	cfg.ServerURL = strings.TrimRight(env("CON10ER_SERVER_URL", agent.SavedServerURL(cfg.DataDir)), "/")
	if cfg.ServerURL == "" {
		return fmt.Errorf("CON10ER_SERVER_URL is required")
	}

	if !agent.Enrolled(cfg.DataDir) {
		token := os.Getenv("CON10ER_ENROLL_TOKEN")
		if token == "" {
			return fmt.Errorf("not enrolled: set CON10ER_ENROLL_TOKEN (create one under Hosts in the web interface)")
		}
		envID, err := agent.Enroll(ctx, cfg, token, os.Getenv("CON10ER_CA_FINGERPRINT"))
		if err != nil {
			return fmt.Errorf("enrollment: %w", err)
		}
		log.Info("enrolled", "environment", envID, "server", cfg.ServerURL)
	}

	a, err := agent.New(cfg)
	if err != nil {
		return err
	}
	go agent.CleanupUpdateHelpers(ctx, cfg.DockerHost)
	log.Info("con10er-agent starting", "version", version.Version, "server", cfg.ServerURL, "docker_host", cfg.DockerHost,
		"host_shell", cfg.HostShell, "deny_privileged", cfg.DenyPrivileged)
	return a.Run(ctx)
}

// runKubeProxy runs the proxy of CON10ER Edge in a Kubernetes cluster (M31).
func runKubeProxy() int {
	var level slog.Level
	_ = level.UnmarshalText([]byte(env("CON10ER_LOG_LEVEL", "info")))
	log := logging.New(os.Stderr, env("CON10ER_LOG_FORMAT", "json"), &level)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	addr := env("CON10ER_PROXY_LISTEN", "127.0.0.1:"+strconv.Itoa(agent.KubeProxyPort))
	p := &agent.KubeProxy{TokenFile: env("CON10ER_PROXY_TOKEN_FILE", agent.KubeProxyTokenFile), Log: log}
	log.Info("con10er-agent kube-proxy starting", "version", version.Version, "listen", addr)
	if err := agent.RunKubeProxy(ctx, addr, p); err != nil {
		log.Error("kube-proxy stopped", "error", err)
		return 1
	}
	return 0
}
