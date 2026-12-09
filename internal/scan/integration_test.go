package scan

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// TestIntegration scans a small image with both scanners against the local
// Docker daemon. It pulls the scanner images and downloads vulnerability
// databases (several hundred MB), so it only runs with CON10ER_TEST_SCAN=1.
// CON10ER_TEST_SCAN_IMAGE overrides the scanned image (default alpine:3.20).
func TestIntegration(t *testing.T) {
	if os.Getenv("CON10ER_TEST_SCAN") != "1" {
		t.Skip("set CON10ER_TEST_SCAN=1 to run scanner containers against the local Docker daemon")
	}
	image := os.Getenv("CON10ER_TEST_SCAN_IMAGE")
	if image == "" {
		image = "alpine:3.20"
	}
	c, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	eng := NewDockerEngine(c)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := eng.EnsureImage(ctx, image); err != nil {
		t.Fatalf("pull %s: %v", image, err)
	}
	r := &Runner{Engine: eng}
	for _, s := range []string{Grype, Trivy} {
		t.Run(s, func(t *testing.T) {
			rep, err := r.Scan(ctx, s, image)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s %s: %d findings (%d fixable), db %s, digest %s, %s",
				s, rep.ScannerVersion, rep.Summary.Total, rep.Summary.Fixable, rep.DBVersion, rep.ImageDigest, rep.Duration)
			if rep.ScannerVersion == "" && s == Grype {
				t.Error("scanner version missing")
			}
		})
	}
}

// TestDockerEngineRun checks container handling (attach, exit code, output
// demultiplexing, removal) with a tiny local image. It needs a Docker daemon
// and only runs with CON10ER_TEST_DOCKER=1; CON10ER_TEST_DOCKER_IMAGE
// overrides the image (default busybox:1.37).
func TestDockerEngineRun(t *testing.T) {
	if os.Getenv("CON10ER_TEST_DOCKER") != "1" {
		t.Skip("set CON10ER_TEST_DOCKER=1 to run containers against the local Docker daemon")
	}
	image := os.Getenv("CON10ER_TEST_DOCKER_IMAGE")
	if image == "" {
		image = "busybox:1.37"
	}
	c, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	eng := NewDockerEngine(c)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := eng.EnsureImage(ctx, image); err != nil {
		t.Fatal(err)
	}
	vol := "con10er-scan-test-volume"
	if err := eng.EnsureVolume(ctx, vol, map[string]string{LabelScanner: "test"}); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = c.VolumeRemove(context.Background(), vol, client.VolumeRemoveOptions{Force: true}) }()

	res, err := eng.Run(ctx, ContainerSpec{
		Image:  image,
		Cmd:    []string{"sh", "-c", `echo '{"ok":true}'; echo oops >&2; ls /cache >/dev/null; exit 3`},
		Mounts: []Mount{{Volume: true, Source: vol, Target: "/cache"}},
		Labels: map[string]string{LabelScanner: "test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || string(res.Stdout) != "{\"ok\":true}\n" || string(res.Stderr) != "oops\n" {
		t.Fatalf("result = %d %q %q", res.ExitCode, res.Stdout, res.Stderr)
	}
	list, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", LabelScanner+"=test")})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("container not removed: %+v", list.Items)
	}

	// Cancellation stops and removes the container.
	cctx, ccancel := context.WithTimeout(ctx, 2*time.Second)
	defer ccancel()
	if _, err := eng.Run(cctx, ContainerSpec{Image: image, Cmd: []string{"sleep", "60"}, Labels: map[string]string{LabelScanner: "test"}}); err == nil {
		t.Fatal("expected cancellation error")
	}
	list, err = c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", LabelScanner+"=test")})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("container not removed after cancel: %d left", len(list.Items))
	}
	if d, err := eng.ImageDigest(ctx, image); err != nil || d == "" {
		t.Fatalf("digest = %q, %v", d, err)
	}
}
