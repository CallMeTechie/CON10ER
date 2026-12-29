package cloudproxy

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
)

// allowedCaps can be added: what Docker gives by default anyway (for services
// that drop ALL first) and locking memory, which counts towards the limit.
var allowedCaps = map[string]bool{
	"AUDIT_WRITE": true, "CHOWN": true, "DAC_OVERRIDE": true, "FOWNER": true, "FSETID": true, "IPC_LOCK": true, "KILL": true,
	"NET_BIND_SERVICE": true, "SETFCAP": true, "SETGID": true, "SETPCAP": true, "SETUID": true, "SYS_CHROOT": true,
}

// droppedCaps are taken from Docker's default set: raw packets (forged
// addresses in the bridge) and device nodes.
var droppedCaps = []string{"MKNOD", "NET_RAW"}

// allowedUlimits do not touch priorities or other containers.
var allowedUlimits = map[string]bool{"core": true, "data": true, "fsize": true, "memlock": true, "nofile": true, "nproc": true, "stack": true}

const (
	maxCPUShares = 1024
	maxOpenFiles = 1 << 20
	maxStopTime  = 120 // seconds
	// minHealthInterval keeps health checks from loading the daemon.
	minHealthInterval = time.Second
)

var (
	platformRE = regexp.MustCompile(`^linux(/[a-z0-9]+(/v[0-9]+)?)?$`)
	tmpfsRE    = regexp.MustCompile(`^(ro|rw|exec|noexec|nosuid|nodev|noatime|size=[0-9]+[kmgKMG]?|mode=[0-7]{1,4}|uid=[0-9]+|gid=[0-9]+)$`)
)

func (c *call) containerCreate() error {
	name := strings.TrimPrefix(c.query.Get("name"), "/")
	if name == "" && c.pol.System {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		name = c.pol.Prefix + "con10er-" + hex.EncodeToString(b)
	}
	if !c.ownContainerName(name) {
		return forbidden("dieser Containername ist nicht erlaubt")
	}
	q := url.Values{"name": {name}}
	if pf := c.query.Get("platform"); pf != "" {
		if !platformRE.MatchString(pf) {
			return forbidden("unbekannte Plattform")
		}
		q.Set("platform", pf)
	}
	var in container.CreateRequest
	if err := c.decode(&in); err != nil {
		return err
	}
	if in.Config == nil {
		return forbidden("ungültige Anfrage")
	}
	if in.HostConfig == nil {
		in.HostConfig = &container.HostConfig{}
	}
	cfg, err := c.config(*in.Config)
	if err != nil {
		return err
	}
	host, err := c.hostConfig(*in.HostConfig)
	if err != nil {
		return err
	}
	if err := c.thaw(cfg.Labels, ""); err != nil {
		return err
	}
	out := container.CreateRequest{Config: cfg, HostConfig: host}
	if in.NetworkingConfig != nil {
		if out.NetworkingConfig, err = c.networking(in.NetworkingConfig); err != nil {
			return err
		}
	}
	img, err := c.image(cfg.Image)
	if err != nil {
		return err
	}
	if !c.pol.System {
		if err := checkImage(img); err != nil {
			return err
		}
	}
	if hexRE.MatchString(cfg.Image) {
		cfg.Image = img.ID
	}

	c.createMu.Lock()
	defer c.createMu.Unlock()
	if !c.pol.System {
		if err := c.checkCount(cfg.Labels[projectLabel], name); err != nil {
			return err
		}
	}
	var created container.CreateResponse
	if err := c.change("/containers/create", q, out, &created); err != nil {
		return err
	}
	// The tag may have moved to another image since it was checked.
	ct, err := c.anyContainer(created.ID)
	if err != nil {
		return err
	}
	if !c.pol.System && ct.Image != img.ID {
		if rm, err := c.do(http.MethodDelete, "/containers/"+ct.ID, url.Values{"force": {"1"}, "v": {"1"}}, nil); err == nil {
			_ = rm.Body.Close()
		}
		return &refusal{http.StatusConflict, "CON10ER Cloud: Das Image wurde gerade aktualisiert. Bitte noch einmal versuchen."}
	}
	writeJSON(c.w, http.StatusCreated, created)
	return nil
}

// change posts body to Docker and reads the JSON answer into v.
func (c *call) change(path string, q url.Values, body, v any) error {
	res, err := c.doJSON(http.MethodPost, path, q, body)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= http.StatusBadRequest {
		return dockerError(res)
	}
	return json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(v)
}

// checkCount enforces MaxContainers. While compose replaces a container both
// exist for a moment, so a replacement may go over the limit, up to twice.
func (c *call) checkCount(project, name string) error {
	limit := c.pol.MaxContainers
	if limit <= 0 {
		return nil
	}
	q := filterQuery(map[string][]string{"label": {projectLabel + "=" + project}})
	q.Set("all", "1")
	list, err := c.ownContainers(q)
	if err != nil {
		return err
	}
	if len(list) >= limit && (!replaceRE.MatchString(name) || len(list) >= 2*limit) {
		return forbidden("ein Stack darf höchstens %d Container haben", limit)
	}
	return nil
}

// config checks the part of a definition that describes the process.
func (c *call) config(in container.Config) (*container.Config, error) {
	rest := in
	out := container.Config{
		Hostname: in.Hostname, Domainname: in.Domainname, User: in.User,
		AttachStdin: in.AttachStdin, AttachStdout: in.AttachStdout, AttachStderr: in.AttachStderr,
		ExposedPorts: in.ExposedPorts, Tty: in.Tty, OpenStdin: in.OpenStdin, StdinOnce: in.StdinOnce,
		Env: in.Env, Cmd: in.Cmd, Entrypoint: in.Entrypoint, Shell: in.Shell, WorkingDir: in.WorkingDir,
		Image: in.Image, Volumes: in.Volumes, NetworkDisabled: in.NetworkDisabled,
		StopSignal: in.StopSignal, StopTimeout: shortStop(in.StopTimeout), Healthcheck: in.Healthcheck, Labels: map[string]string{},
	}
	rest.Hostname, rest.Domainname, rest.User, rest.ExposedPorts = "", "", "", nil
	rest.AttachStdin, rest.AttachStdout, rest.AttachStderr = false, false, false
	rest.Tty, rest.OpenStdin, rest.StdinOnce, rest.NetworkDisabled = false, false, false, false
	rest.Env, rest.Cmd, rest.Entrypoint, rest.Shell, rest.WorkingDir, rest.Image = nil, nil, nil, nil, "", ""
	rest.Volumes, rest.StopSignal, rest.StopTimeout, rest.Healthcheck, rest.Labels = nil, "", nil, nil, nil
	if f := setField(rest); f != "" {
		return nil, forbidden("Angabe %s ist nicht erlaubt", f)
	}
	if !validStopSignal(in.StopSignal) {
		return nil, forbidden("stop_signal %q ist nicht möglich", in.StopSignal)
	}
	for target := range in.Volumes { // anonymous volumes
		if !validTarget(target) {
			return nil, forbidden("ungültiges Ziel %q für ein Volume", target)
		}
	}
	if h := out.Healthcheck; h != nil {
		h.Interval, h.StartInterval = slowDown(h.Interval), slowDown(h.StartInterval)
	}
	if err := c.labels(in.Labels); err != nil {
		return nil, err
	}
	for k, v := range in.Labels {
		// Paths on the CON10ER server.
		if k != projectLabel+".config_files" && k != projectLabel+".environment_file" && k != projectLabel+".working_dir" {
			out.Labels[k] = v
		}
	}
	if c.pol.System {
		out.Labels[OwnerLabel] = c.pol.Prefix
	} else if !c.ownProject(in.Labels) {
		return nil, forbidden("Container gibt es nur in einem Stack")
	}
	return &out, nil
}

// shortStop limits how long a container may take to stop; Docker takes
// negative numbers as forever.
func shortStop(t *int) *int {
	if t != nil && (*t < 0 || *t > maxStopTime) {
		return new(maxStopTime)
	}
	return t
}

// stopSignals ask a process to end. One that means something else, such as
// SIGCONT, would leave it running until the time is up.
var stopSignals = regexp.MustCompile(`^((SIG)?(TERM|INT|QUIT|KILL|HUP|USR1|USR2|WINCH|ABRT|PWR|RTMIN(\+([0-9]|1[0-5]))?)|[1-369]|1[0245]|28|30|3[4-9]|4[0-9])$`)

func validStopSignal(s string) bool { return s == "" || stopSignals.MatchString(strings.ToUpper(s)) }

func slowDown(d time.Duration) time.Duration {
	if d > 0 && d < minHealthInterval {
		return minHealthInterval
	}
	return d
}

// hostConfig checks the part of a definition that reaches out to the host. It
// copies what is allowed; anything left over with a value is refused, so a
// field nobody thought of cannot slip through.
func (c *call) hostConfig(in container.HostConfig) (*container.HostConfig, error) {
	rest := in
	out := container.HostConfig{
		AutoRemove: in.AutoRemove, ReadonlyRootfs: in.ReadonlyRootfs, Init: in.Init, Umask: in.Umask, ShmSize: in.ShmSize,
		RestartPolicy: in.RestartPolicy, ConsoleSize: in.ConsoleSize, GroupAdd: in.GroupAdd, OomScoreAdj: in.OomScoreAdj,
		DNS: in.DNS, DNSOptions: in.DNSOptions, DNSSearch: in.DNSSearch, ExtraHosts: in.ExtraHosts,
		Tmpfs: in.Tmpfs, CapAdd: in.CapAdd, Runtime: c.pol.Runtime,
	}
	rest.AutoRemove, rest.ReadonlyRootfs, rest.Init, rest.Umask, rest.ShmSize = false, false, nil, nil, 0
	rest.RestartPolicy, rest.ConsoleSize, rest.GroupAdd, rest.OomScoreAdj = container.RestartPolicy{}, [2]uint{}, nil, 0
	rest.DNS, rest.DNSOptions, rest.DNSSearch, rest.ExtraHosts = nil, nil, nil, nil
	rest.Tmpfs, rest.CapAdd, rest.CapDrop = nil, nil, nil

	if in.Privileged {
		return nil, forbidden("privileged ist nicht erlaubt")
	}
	// Empty lists (not missing ones) uncover the protected parts of /proc.
	if in.MaskedPaths != nil || in.ReadonlyPaths != nil {
		return nil, forbidden("security_opt systempaths ist nicht erlaubt")
	}
	if !isEmpty(in.PortBindings) || in.PublishAllPorts {
		return nil, forbidden("Host-Ports (ports) gibt es nicht, Apps sind über Domains erreichbar")
	}
	rest.PortBindings = nil
	if in.OomScoreAdj < 0 {
		return nil, forbidden("oom_score_adj unter 0 ist nicht erlaubt")
	}
	if in.Runtime == c.pol.Runtime {
		rest.Runtime = ""
	}
	for _, step := range []func(in, rest, out *container.HostConfig) error{
		c.namespaces, c.volumes, c.resources, c.capabilities, c.logging, c.names,
	} {
		if err := step(&in, &rest, &out); err != nil {
			return nil, err
		}
	}
	if f := setField(rest); f != "" {
		return nil, forbidden("Angabe %s ist nicht erlaubt", f)
	}
	return &out, nil
}

// namespaces checks the modes. "host" is never allowed, "container:" only with
// a container of the customer.
func (c *call) namespaces(in, rest, out *container.HostConfig) error {
	own := func(mode string) (string, error) {
		ref, ok := strings.CutPrefix(mode, "container:")
		if !ok {
			return "", forbidden("Namensraum %q ist nicht erlaubt", mode)
		}
		ct, err := c.container(ref)
		return "container:" + ct.ID, err
	}
	switch m := string(in.NetworkMode); {
	case m == "none", c.pol.System && (m == "" || m == "default" || m == "bridge"):
		out.NetworkMode = in.NetworkMode
	case strings.HasPrefix(m, "container:"):
		m, err := own(m)
		if err != nil {
			return err
		}
		out.NetworkMode = container.NetworkMode(m)
	case m == "", m == "default", m == "bridge", m == "host":
		return forbidden("network_mode %q ist nicht erlaubt, nur Netzwerke des Stacks", m)
	default:
		nw, err := c.network(m)
		if err != nil {
			return err
		}
		out.NetworkMode = container.NetworkMode(nw.Name)
	}
	switch m := string(in.IpcMode); m {
	case "", "none", "private", "shareable":
		out.IpcMode = in.IpcMode
	default:
		m, err := own(m)
		if err != nil {
			return err
		}
		out.IpcMode = container.IpcMode(m)
	}
	if m := string(in.PidMode); m != "" {
		m, err := own(m)
		if err != nil {
			return err
		}
		out.PidMode = container.PidMode(m)
	}
	if in.CgroupnsMode != "" && in.CgroupnsMode != "private" {
		return forbidden("cgroup %q ist nicht erlaubt", in.CgroupnsMode)
	}
	out.CgroupnsMode = "private"
	if in.Isolation != "" && in.Isolation != "default" {
		return forbidden("isolation ist nicht erlaubt")
	}
	rest.NetworkMode, rest.IpcMode, rest.PidMode, rest.CgroupnsMode, rest.Isolation = "", "", "", "", ""
	return nil
}

// validTarget reports whether something may be mounted at t. Mounts over the
// kernel's file systems have been used to get around their protection.
func validTarget(t string) bool {
	if !strings.HasPrefix(t, "/") || strings.ContainsAny(t, ":\x00\n") {
		return false
	}
	top, _, _ := strings.Cut(path.Clean(t)[1:], "/")
	return top != "" && top != "proc" && top != "sys" && (top != "dev" || path.Clean(t) == "/dev/shm")
}

// volumes checks mounts. Only volumes of the customer and tmpfs exist.
func (c *call) volumes(in, rest, out *container.HostConfig) error {
	volume := func(name string) error {
		if ok, err := c.ownVolume(name); err != nil {
			return err
		} else if !ok {
			return forbidden("%q darf nicht eingebunden werden, nur Volumes dieses Kontos (keine Host-Pfade)", name)
		}
		return c.thaw(nil, name)
	}
	for _, b := range in.Binds {
		part := strings.Split(b, ":")
		if len(part) < 2 || len(part) > 3 || !validTarget(part[1]) {
			return forbidden("ungültige Volume-Angabe %q", b)
		}
		if err := volume(part[0]); err != nil {
			return err
		}
		if len(part) == 3 {
			for _, o := range strings.Split(part[2], ",") {
				if o != "ro" && o != "rw" && o != "nocopy" && o != "z" && o != "Z" {
					return forbidden("Volume-Option %q ist nicht erlaubt", o)
				}
			}
		}
		out.Binds = append(out.Binds, b)
	}
	for _, m := range in.Mounts {
		mm := mount.Mount{Type: m.Type, Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly}
		if !validTarget(m.Target) {
			return forbidden("ungültiges Ziel %q für ein Volume", m.Target)
		}
		switch m.Type {
		case mount.TypeVolume:
			if m.Source != "" {
				if err := volume(m.Source); err != nil {
					return err
				}
			}
			if v := m.VolumeOptions; v != nil {
				if d := v.DriverConfig; d != nil && (d.Name != "" && d.Name != "local" || len(d.Options) > 0) {
					return forbidden("Volume-Treiber und -Optionen sind nicht erlaubt")
				}
				if v.Subpath != "" {
					return forbidden("subpath ist nicht erlaubt")
				}
				if err := c.labels(v.Labels); err != nil {
					return err
				}
				mm.VolumeOptions = &mount.VolumeOptions{NoCopy: v.NoCopy, Labels: v.Labels}
			}
			m.VolumeOptions = nil
		case mount.TypeTmpfs:
			if m.Source != "" {
				return forbidden("tmpfs hat keine Quelle")
			}
			if t := m.TmpfsOptions; t != nil {
				if len(t.Options) > 0 {
					return forbidden("tmpfs-Optionen sind nicht erlaubt")
				}
				mm.TmpfsOptions = &mount.TmpfsOptions{SizeBytes: t.SizeBytes, Mode: t.Mode}
			}
			m.TmpfsOptions = nil
		default:
			return forbidden("Einbindung vom Typ %q ist nicht erlaubt, nur Volumes dieses Kontos (keine Host-Pfade)", m.Type)
		}
		m.Type, m.Source, m.Target, m.ReadOnly, m.Consistency = "", "", "", false, ""
		if f := setField(m); f != "" {
			return forbidden("Volume-Angabe %s ist nicht erlaubt", f)
		}
		out.Mounts = append(out.Mounts, mm)
	}
	for target, opts := range in.Tmpfs {
		if !validTarget(target) {
			return forbidden("ungültiges Ziel %q für tmpfs", target)
		}
		for _, o := range strings.Split(opts, ",") {
			if o != "" && !tmpfsRE.MatchString(o) {
				return forbidden("tmpfs-Option %q ist nicht erlaubt", o)
			}
		}
	}
	for _, v := range in.VolumesFrom {
		ref, mode, _ := strings.Cut(v, ":")
		if mode != "" && mode != "ro" && mode != "rw" {
			return forbidden("volumes_from %q ist nicht erlaubt", v)
		}
		ct, err := c.container(ref)
		if err != nil {
			return err
		}
		if mode != "" {
			mode = ":" + mode
		}
		out.VolumesFrom = append(out.VolumesFrom, ct.ID+mode)
	}
	if in.VolumeDriver == "local" {
		rest.VolumeDriver = ""
	}
	rest.Binds, rest.Mounts, rest.VolumesFrom = nil, nil, nil
	return nil
}

// atMost returns v lowered to limit; no value (0 or -1) becomes the limit.
func atMost(v, limit int64) int64 {
	if limit > 0 && (v <= 0 || v > limit) {
		return limit
	}
	return max(v, 0)
}

// resources lowers CPU, memory and processes to the limits of the policy.
func (c *call) resources(in, rest, out *container.HostConfig) error {
	r := in.Resources
	if r.CPUShares < 0 || r.CPUShares > maxCPUShares {
		return forbidden("cpu_shares darf höchstens %d sein", maxCPUShares)
	}
	if r.CPUPeriod != 0 || r.CPUQuota != 0 {
		return forbidden("cpu_period und cpu_quota sind nicht erlaubt, bitte cpus verwenden")
	}
	var pids int64
	if r.PidsLimit != nil {
		pids = *r.PidsLimit
	}
	pids = atMost(pids, c.pol.Pids)
	o := container.Resources{
		CPUShares: r.CPUShares, NanoCPUs: atMost(r.NanoCPUs, c.pol.NanoCPUs), Memory: atMost(r.Memory, c.pol.MemoryBytes),
	}
	if pids > 0 {
		o.PidsLimit = &pids
	}
	// No swap on top of the memory limit.
	o.MemorySwap = o.Memory
	if r.MemoryReservation > 0 {
		o.MemoryReservation = r.MemoryReservation
		if o.Memory > 0 {
			o.MemoryReservation = min(o.MemoryReservation, o.Memory)
		}
	}
	for _, u := range r.Ulimits {
		if u == nil || !allowedUlimits[u.Name] {
			return forbidden("dieses ulimit ist nicht erlaubt")
		}
		if u.Name == "nofile" && (u.Hard < 0 || u.Hard > maxOpenFiles) {
			return forbidden("ulimit nofile darf höchstens %d sein", maxOpenFiles)
		}
		o.Ulimits = append(o.Ulimits, u)
	}
	out.Resources = o
	rest.CPUShares, rest.NanoCPUs, rest.Memory, rest.MemorySwap, rest.MemoryReservation = 0, 0, 0, 0, 0
	rest.PidsLimit, rest.Ulimits = nil, nil
	return nil
}

func (c *call) capabilities(in, rest, out *container.HostConfig) error {
	for _, name := range in.CapAdd {
		n := strings.TrimPrefix(strings.ToUpper(name), "CAP_")
		if !allowedCaps[n] && (n != "DAC_READ_SEARCH" || !c.pol.System) {
			return forbidden("cap_add %q ist nicht erlaubt", name)
		}
	}
	out.CapDrop = slices.Clone(in.CapDrop)
	for _, d := range droppedCaps {
		if !slices.ContainsFunc(in.CapDrop, func(n string) bool {
			n = strings.TrimPrefix(strings.ToUpper(n), "CAP_")
			return n == d || n == "ALL"
		}) {
			out.CapDrop = append(out.CapDrop, d)
		}
	}
	for _, o := range in.SecurityOpt {
		if o != "no-new-privileges" && o != "no-new-privileges:true" && o != "no-new-privileges=true" {
			return forbidden("security_opt %q ist nicht erlaubt", o)
		}
		out.SecurityOpt = []string{"no-new-privileges"}
	}
	rest.SecurityOpt = nil
	return nil
}

// logging keeps logs on the host, with a fixed size.
func (c *call) logging(in, rest, out *container.HostConfig) error {
	switch in.LogConfig.Type {
	case "", "json-file", "local":
		out.LogConfig = container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "10m", "max-file": "3"}}
	case "none":
		out.LogConfig = container.LogConfig{Type: "none"}
	default:
		return forbidden("logging driver %q ist nicht erlaubt", in.LogConfig.Type)
	}
	rest.LogConfig = container.LogConfig{}
	return nil
}

// names checks DNS servers, /etc/hosts entries and old style links.
func (c *call) names(in, rest, _ *container.HostConfig) error {
	for _, d := range in.DNS {
		if !d.IsValid() || d.IsLoopback() || d.IsLinkLocalUnicast() || d.IsUnspecified() {
			return forbidden("DNS-Server %s ist nicht erlaubt", d)
		}
	}
	for _, s := range slices.Concat(in.DNSOptions, in.DNSSearch, in.ExtraHosts) {
		if strings.ContainsAny(s, " \t\r\n\x00") {
			return forbidden("ungültige DNS-Angabe %q", s)
		}
	}
	for _, h := range in.ExtraHosts {
		i := strings.IndexAny(h, ":=")
		if i <= 0 {
			return forbidden("extra_hosts %q ist nicht erlaubt", h)
		}
		// Docker replaces "host-gateway" with the address of the host.
		if _, err := netip.ParseAddr(strings.Trim(h[i+1:], "[]")); err != nil {
			return forbidden("extra_hosts %q ist nicht erlaubt, nur feste IP-Adressen", h)
		}
	}
	// Links work through the network settings. This list is only for the
	// default bridge; compose fills both.
	for _, l := range in.Links {
		name, _, _ := strings.Cut(l, ":")
		if !c.ownContainerName(name) {
			return forbidden("Link %q ist nicht erlaubt", l)
		}
	}
	rest.Links = nil
	return nil
}

// networking checks the networks a new container joins.
func (c *call) networking(in *network.NetworkingConfig) (*network.NetworkingConfig, error) {
	out := &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{}}
	for ref, ep := range in.EndpointsConfig {
		nw, err := c.network(ref)
		if err != nil {
			return nil, err
		}
		if out.EndpointsConfig[nw.Name], err = c.endpoint(ep); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// setField returns the name of the first field with a value, "" if none has.
func setField(v any) string { return setFieldValue(reflect.ValueOf(v)) }

func setFieldValue(v reflect.Value) string {
	for i := range v.NumField() {
		f, t := v.Field(i), v.Type().Field(i)
		if t.Anonymous && f.Kind() == reflect.Struct {
			if name := setFieldValue(f); name != "" {
				return name
			}
		} else if !emptyValue(f) {
			return t.Name
		}
	}
	return ""
}

// isEmpty reports whether v asks for nothing: zero, or lists, maps and
// pointers to such values. {"80/tcp": []} counts as a value.
func isEmpty(v any) bool { return emptyValue(reflect.ValueOf(v)) }

func emptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Slice:
		for i := range v.Len() {
			if !emptyValue(v.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		return v.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return v.IsNil() || emptyValue(v.Elem())
	case reflect.Invalid:
		return true
	default:
		return v.IsZero()
	}
}

// onlyOwnContainers reports whether q finds containers of the customer and no
// others.
func (c *call) onlyOwnContainers(q url.Values) (bool, error) {
	var all []container.Summary
	if err := c.get("/containers/json", q, &all); errors.Is(err, errMissing) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("containers of a volume: %w", err)
	}
	return len(all) > 0 && len(c.keepContainers(all)) == len(all), nil
}
