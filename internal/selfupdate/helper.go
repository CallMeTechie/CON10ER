package selfupdate

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/moby/moby/client"
)

// RunHelper is the "update-helper" command of server and agent: it runs in
// a short-lived container of the new image and replaces the old container
// (see Recreate). It returns the process exit code.
func RunHelper(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet(HelperCommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	old := fs.String("container", "", "ID of the container to replace")
	image := fs.String("image", "", "new image (repository@digest)")
	wait := fs.Duration("wait", 3*time.Second, "delay before stopping the old container")
	health := fs.Duration("health-timeout", 3*time.Minute, "how long the new container may take to become healthy")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *old == "" || *image == "" {
		_, _ = fmt.Fprintln(stderr, "update-helper: --container and --image are required")
		return 2
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	host := strings.TrimSpace(os.Getenv("CON10ER_DOCKER_HOST"))
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := client.New(client.WithHost(host))
	if err != nil {
		log.Error("docker client", "error", err)
		return 1
	}
	defer func() { _ = dc.Close() }()
	// The helper must finish its work even when asked to stop half-way:
	// ignore SIGTERM, a stopped helper would leave no container running.
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if err := Recreate(ctx, dc, RecreateOptions{Container: *old, Image: *image, Wait: *wait, HealthTimeout: *health, Logger: log}); err != nil {
		log.Error("update failed", "error", err)
		return 1
	}
	log.Info("update finished", "image", *image)
	return 0
}
