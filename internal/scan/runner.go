package scan

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Default scanner images. They are pinned so that a scan is reproducible
// and an update is a deliberate change; override them in Runner.
const (
	DefaultGrypeImage = "anchore/grype:v0.122.1"
	DefaultTrivyImage = "aquasec/trivy:0.77.0"
)

// Cache volumes for the vulnerability databases.
const (
	GrypeCacheVolume = "con10er-scan-cache-grype"
	TrivyCacheVolume = "con10er-scan-cache-trivy"
)

// LabelScanner marks scanner containers and cache volumes.
const LabelScanner = "io.con10er.scanner"

// Mount is a bind or volume mount of a scanner container.
type Mount struct {
	Volume   bool // named volume instead of a host path
	Source   string
	Target   string
	ReadOnly bool
}

// ContainerSpec describes a one-off scanner container.
type ContainerSpec struct {
	Image  string
	Cmd    []string
	Env    []string
	Mounts []Mount
	Labels map[string]string
	// HostPID shares the PID namespace of the host (host check collector:
	// command line of dockerd, mounts of the host).
	HostPID bool
}

// RunResult is the outcome of a finished container.
type RunResult struct {
	ExitCode int
	Stdout   []byte
	Stderr   []byte
}

// Engine is the part of the Docker API the runner needs. NewDockerEngine
// implements it with the official client; tests use a fake.
type Engine interface {
	// EnsureImage pulls ref if it is not present locally.
	EnsureImage(ctx context.Context, ref string) error
	// EnsureVolume creates a named volume if it does not exist.
	EnsureVolume(ctx context.Context, name string, labels map[string]string) error
	// Run creates and starts a container, waits for it to exit, collects
	// stdout and stderr, and removes it again — also when ctx ends.
	Run(ctx context.Context, spec ContainerSpec) (RunResult, error)
	// ImageDigest returns a repo digest (repo@sha256:…) of a local image,
	// or its image ID if it has none.
	ImageDigest(ctx context.Context, ref string) (string, error)
}

// Report is the result of one scan.
type Report struct {
	Scanner        string        `json:"scanner"`
	ScannerImage   string        `json:"scannerImage"`
	ScannerVersion string        `json:"scannerVersion,omitempty"`
	Image          string        `json:"image"`
	ImageDigest    string        `json:"imageDigest,omitempty"`
	DBVersion      string        `json:"dbVersion,omitempty"`
	Findings       []Finding     `json:"findings"`
	Summary        Summary       `json:"summary"`
	StartedAt      time.Time     `json:"startedAt"`
	Duration       time.Duration `json:"duration"`
}

// Runner runs scans through an Engine.
type Runner struct {
	Engine     Engine
	GrypeImage string        // default DefaultGrypeImage
	TrivyImage string        // default DefaultTrivyImage
	Timeout    time.Duration // per scan, default 15 min
	// SocketPath is the Docker socket on the host that is mounted into the
	// scanner. Default /var/run/docker.sock.
	SocketPath string
	// RegistryEnv is added to the environment of the scanner container
	// (registry credentials, see package registryauth).
	RegistryEnv []string
	Now         func() time.Time
}

// ErrScanFailed wraps a non-zero scanner exit.
var ErrScanFailed = errors.New("scanner failed")

func (r *Runner) image(scanner string) string {
	switch scanner {
	case Grype:
		if r.GrypeImage != "" {
			return r.GrypeImage
		}
		return DefaultGrypeImage
	default:
		if r.TrivyImage != "" {
			return r.TrivyImage
		}
		return DefaultTrivyImage
	}
}

// validImageRef rejects references that could be taken as scanner flags or
// sources other than the local daemon.
func validImageRef(ref string) error {
	if ref == "" || len(ref) > 512 || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \t\r\n\x00") || strings.Contains(ref, "://") {
		return fmt.Errorf("invalid image reference %q", ref)
	}
	return nil
}

// Spec returns the container spec for scanning image with scanner.
func (r *Runner) Spec(scanner, image string) (ContainerSpec, error) {
	if err := validImageRef(image); err != nil {
		return ContainerSpec{}, err
	}
	socket := r.SocketPath
	if socket == "" {
		socket = "/var/run/docker.sock"
	}
	labels := map[string]string{LabelScanner: scanner}
	sock := Mount{Source: socket, Target: "/var/run/docker.sock", ReadOnly: true}
	switch scanner {
	case Grype:
		return ContainerSpec{
			Image: r.image(Grype),
			// "docker:" makes grype read the image from the daemon only.
			Cmd: []string{"docker:" + image, "-o", "json", "-q"},
			Env: []string{
				"GRYPE_DB_CACHE_DIR=/cache",
				"GRYPE_CHECK_FOR_APP_UPDATE=false",
			},
			Mounts: []Mount{sock, {Volume: true, Source: GrypeCacheVolume, Target: "/cache"}},
			Labels: labels,
		}, nil
	case Trivy:
		return ContainerSpec{
			Image: r.image(Trivy),
			Cmd: []string{
				"image", "--format", "json", "--quiet", "--scanners", "vuln",
				"--image-src", "docker", "--cache-dir", "/cache", image,
			},
			Mounts: []Mount{sock, {Volume: true, Source: TrivyCacheVolume, Target: "/cache"}},
			Labels: labels,
		}, nil
	}
	return ContainerSpec{}, fmt.Errorf("unknown scanner %q", scanner)
}

// Scan scans a local image (name, name:tag or image ID) with scanner
// ("grype" or "trivy").
func (r *Runner) Scan(ctx context.Context, scanner, image string) (Report, error) {
	now := r.Now
	if now == nil {
		now = time.Now
	}
	spec, err := r.Spec(scanner, image)
	if err != nil {
		return Report{}, err
	}
	spec.Env = append(spec.Env, r.RegistryEnv...)
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := now()
	rep := Report{Scanner: scanner, ScannerImage: spec.Image, Image: image, StartedAt: start.UTC()}

	if err := r.Engine.EnsureImage(ctx, spec.Image); err != nil {
		return rep, fmt.Errorf("scanner image %s: %w", spec.Image, err)
	}
	for _, m := range spec.Mounts {
		if m.Volume {
			if err := r.Engine.EnsureVolume(ctx, m.Source, spec.Labels); err != nil {
				return rep, fmt.Errorf("cache volume %s: %w", m.Source, err)
			}
		}
	}
	if d, err := r.Engine.ImageDigest(ctx, image); err == nil {
		rep.ImageDigest = d
	}

	res, err := r.Engine.Run(ctx, spec)
	rep.Duration = now().Sub(start)
	if err != nil {
		if ctx.Err() != nil {
			return rep, fmt.Errorf("%s scan of %s: %w", scanner, image, ctx.Err())
		}
		return rep, fmt.Errorf("%s scan of %s: %w", scanner, image, err)
	}
	if res.ExitCode != 0 {
		return rep, fmt.Errorf("%w: %s exited with code %d: %s", ErrScanFailed, scanner, res.ExitCode, tail(res.Stderr, 1024))
	}
	parsed, err := Parse(scanner, res.Stdout)
	if err != nil {
		return rep, fmt.Errorf("%w: %w; stderr: %s", ErrScanFailed, err, tail(res.Stderr, 512))
	}
	rep.Findings = parsed.Findings
	if rep.Findings == nil {
		rep.Findings = []Finding{}
	}
	rep.Summary = Summarize(rep.Findings)
	rep.ScannerVersion = parsed.ScannerVersion
	rep.DBVersion = parsed.DBVersion
	if rep.ImageDigest == "" {
		rep.ImageDigest = parsed.ImageDigest
	}
	return rep, nil
}

// tail returns the last n bytes of b as trimmed text.
func tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "(no output)"
	}
	return s
}
