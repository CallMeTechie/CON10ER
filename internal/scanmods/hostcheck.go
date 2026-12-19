package scanmods

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Host check after the CIS Docker Benchmark 1.6 (own implementation, own
// wording). The facts come from two places: the Docker API of the host
// (daemon info, containers, images) and a short-lived collector container
// that reads file owners and modes, daemon.json, the audit rules, the
// mounts and the command line of dockerd from the host (read-only).

// BenchmarkName names the benchmark the host check follows.
const BenchmarkName = "CIS Docker Benchmark 1.6"

// DefaultCollectorImage runs the collector script (a busybox shell). It is
// pinned like the scanner images; mirror.gcr.io serves it without the
// pull limits of Docker Hub.
const DefaultCollectorImage = "mirror.gcr.io/library/busybox:1.37"

// Host check results.
const (
	ResultPass = "pass"
	ResultWarn = "warn"
	ResultFail = "fail"
	ResultInfo = "info"
	ResultNA   = "na"
)

// HostSections are the sections of the benchmark.
var HostSections = []struct{ ID, Title string }{
	{"1", "Host-Konfiguration"}, {"2", "Docker-Daemon"}, {"3", "Konfigurationsdateien"}, {"4", "Images & Build-Dateien"},
	{"5", "Container-Laufzeit"}, {"6", "Sicherheitsbetrieb"}, {"7", "Swarm"},
}

// FileStat is the owner and mode of a file on the host.
type FileStat struct {
	Exists bool
	UID    string
	GID    string
	Mode   string // octal, e.g. 644
	Type   string
}

// DaemonFacts are the facts of the Docker daemon from its API.
type DaemonFacts struct {
	ServerVersion      string
	DockerRootDir      string
	Driver             string
	LoggingDriver      string
	CgroupDriver       string
	SecurityOptions    []string
	LiveRestore        bool
	Experimental       bool
	SwarmActive        bool
	InsecureRegistries []string
	Images             int
}

// MountFacts is a mount of a container.
type MountFacts struct {
	Source      string
	Destination string
	RW          bool
	Propagation string
}

// ContainerFacts are the facts of a running container.
type ContainerFacts struct {
	Name           string
	Image          string
	User           string
	Privileged     bool
	CapAdd         []string
	AppArmor       string
	SecurityOpt    []string
	Mounts         []MountFacts
	Ports          []PortFacts
	NetworkMode    string
	Networks       []string
	PidMode        string
	IpcMode        string
	UTSMode        string
	UsernsMode     string
	Memory         int64
	CPUShares      int64
	NanoCPUs       int64
	CPUQuota       int64
	ReadonlyRootfs bool
	RestartPolicy  string
	RestartMax     int
	Devices        int
	CgroupParent   string
	PidsLimit      int64
	HasHealth      bool
}

// PortFacts is a published port.
type PortFacts struct {
	HostIP   string
	HostPort int
}

// ImageFacts are the facts of an image in use.
type ImageFacts struct {
	Ref         string
	User        string
	Healthcheck bool
}

// HostFacts are all facts of a host check.
type HostFacts struct {
	Daemon     DaemonFacts
	Files      map[string]FileStat
	DaemonJSON map[string]any
	// DaemonArgs is the command line of dockerd (and ExecStart of docker.service).
	DaemonArgs   []string
	AuditRules   []string
	Mounts       []string
	DockerGID    string
	DockerGroup  string // members of the docker group
	Containers   []ContainerFacts
	Images       []ImageFacts
	AllImages    int
	AllStopped   int
	CollectorErr string
}

// Paths the collector looks at (besides certs.d and TLS files).
var collectorPaths = []string{
	"/usr/bin/dockerd", "/run/containerd", "/var/lib/docker", "/etc/docker", "/etc/docker/daemon.json", "/etc/docker/certs.d",
	"/lib/systemd/system/docker.service", "/usr/lib/systemd/system/docker.service", "/etc/systemd/system/docker.service",
	"/lib/systemd/system/docker.socket", "/usr/lib/systemd/system/docker.socket", "/etc/systemd/system/docker.socket",
	"/run/containerd/containerd.sock", "/var/run/docker.sock", "/run/docker.sock", "/etc/default/docker", "/etc/sysconfig/docker",
	"/etc/containerd/config.toml", "/usr/bin/containerd", "/usr/bin/containerd-shim", "/usr/bin/containerd-shim-runc-v1",
	"/usr/bin/containerd-shim-runc-v2", "/usr/bin/runc",
}

// CollectorScript is the shell script of the collector container. The host
// root is mounted read-only at /host; the container shares the host's PID
// namespace to read the command line of dockerd and the host's mounts.
func CollectorScript() string {
	var b strings.Builder
	b.WriteString(`R=/host
st() { if [ -e "$R$1" ]; then echo "S|$1|1|$(stat -c '%u|%g|%a|%F' "$R$1" 2>/dev/null)"; else echo "S|$1|0||||"; fi; }
`)
	b.WriteString("for f in " + strings.Join(collectorPaths, " ") + "; do st \"$f\"; done\n")
	b.WriteString(`if [ -d $R/etc/docker/certs.d ]; then find $R/etc/docker/certs.d -type f 2>/dev/null | while read -r f; do st "${f#$R}"; done; fi
if [ -f $R/etc/docker/daemon.json ]; then
  echo "D|$(base64 < $R/etc/docker/daemon.json | tr -d '\n')"
  for p in $(grep -o '"tls[a-z]*" *: *"[^"]*"' $R/etc/docker/daemon.json | sed 's/.*: *"//; s/"$//'); do st "$p"; done
fi
for f in $R/etc/audit/audit.rules $R/etc/audit/rules.d/*.rules; do [ -f "$f" ] && sed 's/^/A|/' "$f"; done
awk '{print "M|"$2}' /proc/1/mounts 2>/dev/null
for p in /proc/[0-9]*; do a=$(tr '\0' '\n' < "$p/cmdline" 2>/dev/null | head -n 1); case "$a" in */dockerd|dockerd) echo "C|$(tr '\0' ' ' < "$p/cmdline" | tr '\n' ' ')";; esac; done
for f in /lib/systemd/system/docker.service /usr/lib/systemd/system/docker.service /etc/systemd/system/docker.service; do
  [ -f "$R$f" ] && grep -h '^ExecStart=' "$R$f" | sed 's/^/U|/'
done
grep '^docker:' $R/etc/group 2>/dev/null | sed 's/^/G|/'
echo "END|ok"
`)
	return b.String()
}

// ParseCollector reads the output of the collector script into facts.
func ParseCollector(out string, f *HostFacts) error {
	if f.Files == nil {
		f.Files = map[string]FileStat{}
	}
	ended := false
	for line := range strings.SplitSeq(out, "\n") {
		kind, rest, ok := strings.Cut(strings.TrimRight(line, "\r"), "|")
		if !ok {
			continue
		}
		switch kind {
		case "S":
			p := strings.Split(rest, "|")
			if len(p) < 6 {
				continue
			}
			f.Files[p[0]] = FileStat{Exists: p[1] == "1", UID: p[2], GID: p[3], Mode: p[4], Type: p[5]}
		case "D":
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
			if err != nil {
				continue
			}
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				f.DaemonJSON = m
			}
		case "A":
			if r := strings.TrimSpace(rest); r != "" && !strings.HasPrefix(r, "#") {
				f.AuditRules = append(f.AuditRules, r)
			}
		case "M":
			f.Mounts = append(f.Mounts, strings.TrimSpace(rest))
		case "C", "U":
			f.DaemonArgs = append(f.DaemonArgs, strings.TrimSpace(strings.TrimPrefix(rest, "ExecStart=")))
		case "G":
			p := strings.Split(rest, ":")
			if len(p) >= 3 {
				f.DockerGID = p[2]
			}
			if len(p) >= 4 {
				f.DockerGroup = p[3]
			}
		case "END":
			ended = true
		}
	}
	if !ended {
		return fmt.Errorf("collector output incomplete")
	}
	return nil
}

// daemonSetting returns a setting of dockerd from daemon.json or the command line.
func (f *HostFacts) daemonSetting(key string) (string, bool) {
	if v, ok := f.DaemonJSON[key]; ok {
		switch t := v.(type) {
		case string:
			return t, true
		case bool:
			return strconv.FormatBool(t), true
		case float64:
			return strconv.FormatFloat(t, 'f', -1, 64), true
		default:
			b, _ := json.Marshal(t)
			return string(b), true
		}
	}
	for _, args := range f.DaemonArgs {
		for _, a := range strings.Fields(args) {
			if a == "--"+key {
				return "true", true
			}
			if v, ok := strings.CutPrefix(a, "--"+key+"="); ok {
				return v, true
			}
		}
	}
	return "", false
}

func (f *HostFacts) hasSecurityOption(name string) bool {
	return slices.ContainsFunc(f.Daemon.SecurityOptions, func(s string) bool { return strings.Contains(s, "name="+name) || s == name })
}

// check is one recommendation of the benchmark.
type check struct {
	id, title string
	// sev is the severity of a failed check.
	sev       string
	automated bool
	eval      func(f *HostFacts) (result, value string)
	// daemon is a daemon.json line that fixes the check.
	daemon string
	fix    string
}

func manual(hint string) func(*HostFacts) (string, string) {
	return func(*HostFacts) (string, string) { return ResultInfo, hint }
}

// auditCheck checks that a path has an audit rule (na when it does not exist).
func auditCheck(path string) func(*HostFacts) (string, string) {
	return func(f *HostFacts) (string, string) {
		if path == "/var/lib/docker" && f.Daemon.DockerRootDir != "" {
			path = f.Daemon.DockerRootDir
		}
		if st, ok := f.Files[path]; ok && !st.Exists {
			return ResultNA, "nicht vorhanden"
		}
		if f.CollectorErr != "" {
			return ResultWarn, "nicht prüfbar: " + f.CollectorErr
		}
		for _, r := range f.AuditRules {
			if strings.Contains(r, path) {
				return ResultPass, r
			}
		}
		return ResultFail, "keine Audit-Regel"
	}
}

func firstExisting(f *HostFacts, paths ...string) (string, FileStat, bool) {
	for _, p := range paths {
		if st, ok := f.Files[p]; ok && st.Exists {
			return p, st, true
		}
	}
	return "", FileStat{}, false
}

// ownerCheck: every existing path is owned by root and group root (or gid).
func ownerCheck(group string, paths ...string) func(*HostFacts) (string, string) {
	return func(f *HostFacts) (string, string) {
		if f.CollectorErr != "" {
			return ResultWarn, "nicht prüfbar: " + f.CollectorErr
		}
		p, st, ok := firstExisting(f, paths...)
		if !ok {
			return ResultNA, "nicht vorhanden"
		}
		wantGID := "0"
		if group == "docker" && f.DockerGID != "" {
			wantGID = f.DockerGID
		}
		if st.UID == "0" && (st.GID == "0" || st.GID == wantGID) {
			return ResultPass, p + " · " + st.UID + ":" + st.GID
		}
		return ResultFail, p + " gehört " + st.UID + ":" + st.GID
	}
}

// modeCheck: the mode of every existing path is at most max (octal).
func modeCheck(maxMode string, paths ...string) func(*HostFacts) (string, string) {
	return func(f *HostFacts) (string, string) {
		if f.CollectorErr != "" {
			return ResultWarn, "nicht prüfbar: " + f.CollectorErr
		}
		p, st, ok := firstExisting(f, paths...)
		if !ok {
			return ResultNA, "nicht vorhanden"
		}
		if modeWithin(st.Mode, maxMode) {
			return ResultPass, p + " · " + st.Mode
		}
		return ResultFail, p + " hat " + st.Mode + " (höchstens " + maxMode + ")"
	}
}

// prefixCheck checks every file under a directory with fn.
func prefixCheck(prefix string, fn func(FileStat) bool, what string) func(*HostFacts) (string, string) {
	return func(f *HostFacts) (string, string) {
		if f.CollectorErr != "" {
			return ResultWarn, "nicht prüfbar: " + f.CollectorErr
		}
		var bad []string
		n := 0
		for p, st := range f.Files {
			if !st.Exists || !strings.HasPrefix(p, prefix+"/") {
				continue
			}
			n++
			if !fn(st) {
				bad = append(bad, p)
			}
		}
		if n == 0 {
			return ResultNA, "keine Dateien"
		}
		if len(bad) > 0 {
			slices.Sort(bad)
			return ResultFail, what + ": " + strings.Join(limitList(bad, 5), ", ")
		}
		return ResultPass, strconv.Itoa(n) + " Dateien"
	}
}

// tlsFileCheck checks the TLS file named by a daemon setting.
func tlsFileCheck(key string, owner bool, maxMode string) func(*HostFacts) (string, string) {
	return func(f *HostFacts) (string, string) {
		p, ok := f.daemonSetting(key)
		if !ok || p == "" {
			return ResultNA, "kein TLS konfiguriert"
		}
		if owner {
			return ownerCheck("root", p)(f)
		}
		return modeCheck(maxMode, p)(f)
	}
}

func modeWithin(mode, maxMode string) bool {
	m, err1 := strconv.ParseUint(mode, 8, 32)
	x, err2 := strconv.ParseUint(maxMode, 8, 32)
	if err1 != nil || err2 != nil {
		return false
	}
	return m&^x == 0
}

func limitList(l []string, n int) []string {
	if len(l) <= n {
		return l
	}
	return append(slices.Clone(l[:n]), fmt.Sprintf("+%d weitere", len(l)-n))
}

// containerCheck fails when bad returns true for a container; the value
// lists the containers.
func containerCheck(bad func(c ContainerFacts, f *HostFacts) bool, failResult string) func(*HostFacts) (string, string) {
	return func(f *HostFacts) (string, string) {
		if len(f.Containers) == 0 {
			return ResultNA, "keine laufenden Container"
		}
		var names []string
		for _, c := range f.Containers {
			if bad(c, f) {
				names = append(names, c.Name)
			}
		}
		if len(names) == 0 {
			return ResultPass, strconv.Itoa(len(f.Containers)) + " Container geprüft"
		}
		slices.Sort(names)
		return failResult, strings.Join(limitList(names, 6), ", ")
	}
}

func settingIs(key, want string, defaultOK bool) func(*HostFacts) (string, string) {
	return func(f *HostFacts) (string, string) {
		v, ok := f.daemonSetting(key)
		if !ok {
			if defaultOK {
				return ResultPass, key + " nicht gesetzt (Standard)"
			}
			return ResultFail, key + " nicht gesetzt"
		}
		if v == want {
			return ResultPass, key + "=" + v
		}
		return ResultFail, key + "=" + v
	}
}

var sensitiveHostDirs = []string{"/", "/boot", "/dev", "/etc", "/lib", "/proc", "/sys", "/usr"}

var hostChecks = []check{
	// 1 Host
	{id: "1.1.1", title: "Eigene Partition für Container-Daten", sev: SevMedium, automated: true, eval: func(f *HostFacts) (string, string) {
		root := f.Daemon.DockerRootDir
		if root == "" {
			root = "/var/lib/docker"
		}
		if len(f.Mounts) == 0 {
			return ResultWarn, "Mounts des Hosts nicht lesbar"
		}
		if slices.Contains(f.Mounts, root) {
			return ResultPass, root + " ist eine eigene Partition"
		}
		return ResultFail, root + " liegt auf der System-Partition"
	}, fix: "Das Docker-Datenverzeichnis auf eine eigene Partition legen, damit volle Container das System nicht lahmlegen."},
	{id: "1.1.2", title: "Nur vertrauenswürdige Benutzer in der Gruppe docker", sev: SevMedium, eval: func(f *HostFacts) (string, string) {
		if f.CollectorErr != "" {
			return ResultWarn, "nicht prüfbar"
		}
		if strings.TrimSpace(f.DockerGroup) == "" {
			return ResultPass, "Gruppe docker ohne Mitglieder"
		}
		return ResultWarn, "Mitglieder: " + f.DockerGroup + " – prüfen"
	}, fix: "Mitglieder der Gruppe docker haben root-Rechte auf dem Host. Nur Konten aufnehmen, die das wirklich brauchen."},
	{id: "1.1.3", title: "Audit für den Docker-Daemon", sev: SevLow, automated: true, eval: auditCheck("/usr/bin/dockerd"), fix: auditFix("/usr/bin/dockerd")},
	{id: "1.1.4", title: "Audit für /run/containerd", sev: SevLow, automated: true, eval: auditCheck("/run/containerd"), fix: auditFix("/run/containerd")},
	{id: "1.1.5", title: "Audit für das Docker-Datenverzeichnis", sev: SevLow, automated: true, eval: auditCheck("/var/lib/docker"), fix: auditFix("/var/lib/docker")},
	{id: "1.1.6", title: "Audit für /etc/docker", sev: SevLow, automated: true, eval: auditCheck("/etc/docker"), fix: auditFix("/etc/docker")},
	{id: "1.1.7", title: "Audit für docker.service", sev: SevLow, automated: true, eval: auditCheck("/lib/systemd/system/docker.service"), fix: auditFix("/lib/systemd/system/docker.service")},
	{id: "1.1.8", title: "Audit für containerd.sock", sev: SevLow, automated: true, eval: auditCheck("/run/containerd/containerd.sock"), fix: auditFix("/run/containerd/containerd.sock")},
	{id: "1.1.9", title: "Audit für docker.socket", sev: SevLow, automated: true, eval: auditCheck("/lib/systemd/system/docker.socket"), fix: auditFix("/lib/systemd/system/docker.socket")},
	{id: "1.1.10", title: "Audit für /etc/default/docker", sev: SevLow, automated: true, eval: auditCheck("/etc/default/docker"), fix: auditFix("/etc/default/docker")},
	{id: "1.1.11", title: "Audit für /etc/docker/daemon.json", sev: SevLow, automated: true, eval: auditCheck("/etc/docker/daemon.json"), fix: auditFix("/etc/docker/daemon.json")},
	{id: "1.1.12", title: "Audit für /etc/containerd/config.toml", sev: SevLow, automated: true, eval: auditCheck("/etc/containerd/config.toml"), fix: auditFix("/etc/containerd/config.toml")},
	{id: "1.1.13", title: "Audit für /etc/sysconfig/docker", sev: SevLow, automated: true, eval: auditCheck("/etc/sysconfig/docker"), fix: auditFix("/etc/sysconfig/docker")},
	{id: "1.1.14", title: "Audit für /usr/bin/containerd", sev: SevLow, automated: true, eval: auditCheck("/usr/bin/containerd"), fix: auditFix("/usr/bin/containerd")},
	{id: "1.1.15", title: "Audit für /usr/bin/containerd-shim", sev: SevLow, automated: true, eval: auditCheck("/usr/bin/containerd-shim"), fix: auditFix("/usr/bin/containerd-shim")},
	{id: "1.1.16", title: "Audit für /usr/bin/containerd-shim-runc-v1", sev: SevLow, automated: true, eval: auditCheck("/usr/bin/containerd-shim-runc-v1"), fix: auditFix("/usr/bin/containerd-shim-runc-v1")},
	{id: "1.1.17", title: "Audit für /usr/bin/containerd-shim-runc-v2", sev: SevLow, automated: true, eval: auditCheck("/usr/bin/containerd-shim-runc-v2"), fix: auditFix("/usr/bin/containerd-shim-runc-v2")},
	{id: "1.1.18", title: "Audit für /usr/bin/runc", sev: SevLow, automated: true, eval: auditCheck("/usr/bin/runc"), fix: auditFix("/usr/bin/runc")},
	{id: "1.2.1", title: "Host gehärtet", sev: SevInfo, eval: manual("manuell prüfen: Updates, Dienste, Zugänge des Hosts")},
	{id: "1.2.2", title: "Docker auf aktuellem Stand", sev: SevInfo, eval: func(f *HostFacts) (string, string) {
		return ResultInfo, "Version " + f.Daemon.ServerVersion + " – mit den Versionshinweisen von Docker abgleichen"
	}},
	// 2 Daemon
	{id: "2.1", title: "Daemon ohne root (rootless), wo möglich", sev: SevInfo, eval: func(f *HostFacts) (string, string) {
		if f.hasSecurityOption("rootless") {
			return ResultPass, "rootless"
		}
		return ResultInfo, "Daemon läuft als root – rootless ist nicht überall möglich"
	}},
	{id: "2.2", title: "Verkehr zwischen Containern begrenzt (icc)", sev: SevMedium, automated: true, eval: settingIs("icc", "false", false),
		daemon: `"icc": false`, fix: "Container im Standard-Bridge-Netz sprechen sonst ungehindert miteinander. Eigene Netzwerke je Stack verwenden und icc abschalten."},
	{id: "2.3", title: "Log-Level info", sev: SevLow, automated: true, eval: func(f *HostFacts) (string, string) {
		v, ok := f.daemonSetting("log-level")
		if !ok || v == "info" {
			return ResultPass, "info"
		}
		return ResultFail, "log-level=" + v
	}, daemon: `"log-level": "info"`},
	{id: "2.4", title: "Docker darf iptables anpassen", sev: SevMedium, automated: true, eval: settingIs("iptables", "true", true), daemon: `"iptables": true`},
	{id: "2.5", title: "Keine unsicheren Registries", sev: SevHigh, automated: true, eval: func(f *HostFacts) (string, string) {
		var bad []string
		for _, r := range f.Daemon.InsecureRegistries {
			if !strings.HasPrefix(r, "127.") && r != "::1/128" {
				bad = append(bad, r)
			}
		}
		if len(bad) > 0 {
			return ResultFail, strings.Join(bad, ", ")
		}
		return ResultPass, "keine"
	}, fix: "Registries nur über TLS ansprechen; insecure-registries leeren."},
	{id: "2.6", title: "Kein aufs als Speichertreiber", sev: SevMedium, automated: true, eval: func(f *HostFacts) (string, string) {
		if f.Daemon.Driver == "aufs" {
			return ResultFail, "aufs"
		}
		return ResultPass, f.Daemon.Driver
	}},
	{id: "2.7", title: "TLS-Authentifizierung, wenn der Daemon über TCP erreichbar ist", sev: SevHigh, automated: true, eval: func(f *HostFacts) (string, string) {
		hosts, _ := f.daemonSetting("hosts")
		h2, _ := f.daemonSetting("H")
		all := hosts + " " + h2 + " " + strings.Join(f.DaemonArgs, " ")
		if !strings.Contains(all, "tcp://") {
			return ResultNA, "nur Unix-Socket"
		}
		if v, _ := f.daemonSetting("tlsverify"); v == "true" {
			return ResultPass, "tlsverify"
		}
		return ResultFail, "TCP ohne tlsverify"
	}, daemon: `"tlsverify": true`},
	{id: "2.8", title: "Standard-ulimit festgelegt", sev: SevLow, eval: func(f *HostFacts) (string, string) {
		if _, ok := f.daemonSetting("default-ulimits"); ok {
			return ResultPass, "default-ulimits gesetzt"
		}
		return ResultWarn, "nicht gesetzt – nach Bedarf festlegen"
	}},
	{id: "2.9", title: "User-Namespaces aktiviert", sev: SevMedium, automated: true, eval: func(f *HostFacts) (string, string) {
		if _, ok := f.daemonSetting("userns-remap"); ok || f.hasSecurityOption("userns") {
			return ResultPass, "userns-remap"
		}
		return ResultWarn, "nicht aktiv – verträgt sich nicht mit jedem Volume"
	}, daemon: `"userns-remap": "default"`},
	{id: "2.10", title: "Standard-cgroup verwendet", sev: SevLow, automated: true, eval: func(f *HostFacts) (string, string) {
		if v, ok := f.daemonSetting("cgroup-parent"); ok && v != "" {
			return ResultWarn, "cgroup-parent=" + v + " – bewusst gesetzt?"
		}
		return ResultPass, "Standard"
	}},
	{id: "2.11", title: "Basisgröße von Containern nur bei Bedarf geändert", sev: SevLow, automated: true, eval: func(f *HostFacts) (string, string) {
		if v, ok := f.daemonSetting("storage-opts"); ok && strings.Contains(v, "basesize") {
			return ResultWarn, v
		}
		return ResultPass, "Standard"
	}},
	{id: "2.12", title: "Autorisierung für Docker-Aufrufe", sev: SevLow, eval: func(f *HostFacts) (string, string) {
		if v, ok := f.daemonSetting("authorization-plugins"); ok && v != "[]" {
			return ResultPass, v
		}
		return ResultWarn, "kein Autorisierungs-Plugin – den Zugriff regelt CON10ER"
	}},
	{id: "2.13", title: "Zentrales Logging", sev: SevLow, eval: func(f *HostFacts) (string, string) {
		d := f.Daemon.LoggingDriver
		if d == "" || d == "json-file" || d == "local" {
			return ResultWarn, "Log-Treiber " + orDefault(d, "json-file") + " – Logs bleiben auf dem Host"
		}
		return ResultPass, d
	}},
	{id: "2.14", title: "Keine neuen Privilegien für Container", sev: SevHigh, automated: true, eval: settingIs("no-new-privileges", "true", false),
		daemon: `"no-new-privileges": true`, fix: "Ohne no-new-privileges kann ein Prozess über setuid-Programme mehr Rechte bekommen als beim Start."},
	{id: "2.15", title: "Live-Restore aktiviert", sev: SevMedium, automated: true, eval: func(f *HostFacts) (string, string) {
		if f.Daemon.LiveRestore {
			return ResultPass, "aktiv"
		}
		if f.Daemon.SwarmActive {
			return ResultNA, "mit Swarm nicht möglich"
		}
		return ResultFail, "nicht aktiv"
	}, daemon: `"live-restore": true`, fix: "Mit Live-Restore laufen Container weiter, während der Docker-Daemon neu startet."},
	{id: "2.16", title: "Userland-Proxy deaktiviert", sev: SevMedium, automated: true, eval: settingIs("userland-proxy", "false", false),
		daemon: `"userland-proxy": false`, fix: "Ohne Userland-Proxy leitet der Kernel veröffentlichte Ports weiter – weniger Angriffsfläche."},
	{id: "2.17", title: "seccomp-Profil des Daemons nur bewusst geändert", sev: SevMedium, automated: true, eval: func(f *HostFacts) (string, string) {
		if v, ok := f.daemonSetting("seccomp-profile"); ok && v != "" && v != "builtin" {
			if v == "unconfined" {
				return ResultFail, "seccomp-profile=unconfined"
			}
			return ResultWarn, "eigenes Profil " + v
		}
		return ResultPass, "Standardprofil"
	}},
	{id: "2.18", title: "Keine experimentellen Funktionen im Betrieb", sev: SevLow, automated: true, eval: func(f *HostFacts) (string, string) {
		if f.Daemon.Experimental {
			return ResultFail, "experimental aktiv"
		}
		return ResultPass, "aus"
	}, daemon: `"experimental": false`},
	// 3 Files
	{id: "3.1", title: "docker.service gehört root:root", sev: SevMedium, automated: true,
		eval: ownerCheck("root", "/etc/systemd/system/docker.service", "/lib/systemd/system/docker.service", "/usr/lib/systemd/system/docker.service")},
	{id: "3.2", title: "docker.service hat Rechte 644 oder strenger", sev: SevMedium, automated: true,
		eval: modeCheck("644", "/etc/systemd/system/docker.service", "/lib/systemd/system/docker.service", "/usr/lib/systemd/system/docker.service")},
	{id: "3.3", title: "docker.socket gehört root:root", sev: SevMedium, automated: true,
		eval: ownerCheck("root", "/etc/systemd/system/docker.socket", "/lib/systemd/system/docker.socket", "/usr/lib/systemd/system/docker.socket")},
	{id: "3.4", title: "docker.socket hat Rechte 644 oder strenger", sev: SevMedium, automated: true,
		eval: modeCheck("644", "/etc/systemd/system/docker.socket", "/lib/systemd/system/docker.socket", "/usr/lib/systemd/system/docker.socket")},
	{id: "3.5", title: "/etc/docker gehört root:root", sev: SevMedium, automated: true, eval: ownerCheck("root", "/etc/docker")},
	{id: "3.6", title: "/etc/docker hat Rechte 755 oder strenger", sev: SevMedium, automated: true, eval: modeCheck("755", "/etc/docker")},
	{id: "3.7", title: "Registry-Zertifikate gehören root:root", sev: SevMedium, automated: true,
		eval: prefixCheck("/etc/docker/certs.d", func(s FileStat) bool { return s.UID == "0" && s.GID == "0" }, "falscher Besitzer")},
	{id: "3.8", title: "Registry-Zertifikate haben Rechte 444 oder strenger", sev: SevMedium, automated: true,
		eval: prefixCheck("/etc/docker/certs.d", func(s FileStat) bool { return modeWithin(s.Mode, "444") }, "zu offen")},
	{id: "3.9", title: "TLS-CA-Zertifikat gehört root:root", sev: SevMedium, automated: true, eval: tlsFileCheck("tlscacert", true, "")},
	{id: "3.10", title: "TLS-CA-Zertifikat hat Rechte 444 oder strenger", sev: SevMedium, automated: true, eval: tlsFileCheck("tlscacert", false, "444")},
	{id: "3.11", title: "Server-Zertifikat gehört root:root", sev: SevMedium, automated: true, eval: tlsFileCheck("tlscert", true, "")},
	{id: "3.12", title: "Server-Zertifikat hat Rechte 444 oder strenger", sev: SevMedium, automated: true, eval: tlsFileCheck("tlscert", false, "444")},
	{id: "3.13", title: "Server-Schlüssel gehört root:root", sev: SevHigh, automated: true, eval: tlsFileCheck("tlskey", true, "")},
	{id: "3.14", title: "Server-Schlüssel hat Rechte 400", sev: SevHigh, automated: true, eval: tlsFileCheck("tlskey", false, "400")},
	{id: "3.15", title: "docker.sock gehört root:docker", sev: SevHigh, automated: true, eval: ownerCheck("docker", "/var/run/docker.sock", "/run/docker.sock")},
	{id: "3.16", title: "docker.sock hat Rechte 660 oder strenger", sev: SevHigh, automated: true, eval: modeCheck("660", "/var/run/docker.sock", "/run/docker.sock")},
	{id: "3.17", title: "daemon.json gehört root:root", sev: SevMedium, automated: true, eval: ownerCheck("root", "/etc/docker/daemon.json")},
	{id: "3.18", title: "daemon.json hat Rechte 644 oder strenger", sev: SevMedium, automated: true, eval: modeCheck("644", "/etc/docker/daemon.json")},
	{id: "3.19", title: "/etc/default/docker gehört root:root", sev: SevMedium, automated: true, eval: ownerCheck("root", "/etc/default/docker")},
	{id: "3.20", title: "/etc/sysconfig/docker gehört root:root", sev: SevMedium, automated: true, eval: ownerCheck("root", "/etc/sysconfig/docker")},
	{id: "3.21", title: "/etc/sysconfig/docker hat Rechte 644 oder strenger", sev: SevMedium, automated: true, eval: modeCheck("644", "/etc/sysconfig/docker")},
	{id: "3.22", title: "/etc/default/docker hat Rechte 644 oder strenger", sev: SevMedium, automated: true, eval: modeCheck("644", "/etc/default/docker")},
	{id: "3.23", title: "containerd.sock gehört root:root", sev: SevMedium, automated: true, eval: ownerCheck("root", "/run/containerd/containerd.sock")},
	{id: "3.24", title: "containerd.sock hat Rechte 660 oder strenger", sev: SevMedium, automated: true, eval: modeCheck("660", "/run/containerd/containerd.sock")},
	// 4 Images
	{id: "4.1", title: "Container laufen mit eigenem Benutzer", sev: SevMedium, automated: true, eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
		u := strings.TrimSpace(c.User)
		return u == "" || u == "root" || u == "0" || strings.HasPrefix(u, "0:") || strings.HasPrefix(u, "root:")
	}, ResultWarn), fix: "Im Image oder mit user: einen unprivilegierten Benutzer setzen."},
	{id: "4.2", title: "Nur vertrauenswürdige Basis-Images", sev: SevInfo, eval: manual("manuell prüfen: Herkunft der Images")},
	{id: "4.3", title: "Keine unnötigen Pakete in Images", sev: SevInfo, eval: manual("manuell prüfen – die SBOM zeigt, was enthalten ist")},
	{id: "4.4", title: "Images gescannt und mit Sicherheits-Updates neu gebaut", sev: SevInfo, eval: manual("siehe Schwachstellen › Images")},
	{id: "4.5", title: "Content Trust für Docker aktiviert", sev: SevLow, eval: manual("manuell prüfen: DOCKER_CONTENT_TRUST=1 für Pulls auf dem Host")},
	{id: "4.6", title: "HEALTHCHECK in den Images", sev: SevLow, automated: true, eval: func(f *HostFacts) (string, string) {
		if len(f.Images) == 0 {
			return ResultNA, "keine Images in Benutzung"
		}
		var bad []string
		for _, im := range f.Images {
			if !im.Healthcheck {
				bad = append(bad, im.Ref)
			}
		}
		if len(bad) == 0 {
			return ResultPass, strconv.Itoa(len(f.Images)) + " Images"
		}
		slices.Sort(bad)
		return ResultWarn, strings.Join(limitList(bad, 5), ", ")
	}},
	{id: "4.7", title: "Paket-Updates nicht allein im Dockerfile", sev: SevInfo, eval: manual("manuell prüfen (Dockerfile)")},
	{id: "4.8", title: "setuid- und setgid-Rechte in Images entfernt", sev: SevInfo, eval: manual("manuell prüfen (Dockerfile)")},
	{id: "4.9", title: "COPY statt ADD im Dockerfile", sev: SevInfo, eval: manual("manuell prüfen (Dockerfile)")},
	{id: "4.10", title: "Keine Secrets in Dockerfiles", sev: SevInfo, eval: manual("siehe Schwachstellen › Secrets")},
	{id: "4.11", title: "Nur geprüfte Pakete installiert", sev: SevInfo, eval: manual("manuell prüfen (Dockerfile)")},
	{id: "4.12", title: "Signierte Artefakte geprüft", sev: SevInfo, eval: manual("manuell prüfen")},
	// 5 Runtime
	{id: "5.1", title: "AppArmor-Profil aktiv", sev: SevMedium, automated: true, eval: func(f *HostFacts) (string, string) {
		if !f.hasSecurityOption("apparmor") {
			return ResultNA, "AppArmor auf dem Host nicht aktiv"
		}
		return containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return c.AppArmor == "unconfined" || slices.Contains(c.SecurityOpt, "apparmor=unconfined") || slices.Contains(c.SecurityOpt, "apparmor:unconfined")
		}, ResultFail)(f)
	}},
	{id: "5.2", title: "SELinux-Optionen gesetzt", sev: SevMedium, automated: true, eval: func(f *HostFacts) (string, string) {
		if !f.hasSecurityOption("selinux") {
			return ResultNA, "SELinux auf dem Host nicht aktiv"
		}
		return containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return slices.ContainsFunc(c.SecurityOpt, func(s string) bool {
				return strings.Contains(s, "label=disable") || strings.Contains(s, "label:disable")
			})
		}, ResultFail)(f)
	}},
	{id: "5.3", title: "Linux-Capabilities beschränkt", sev: SevHigh, automated: true, eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
		return slices.ContainsFunc(c.CapAdd, func(cp string) bool {
			return slices.Contains(dangerousCaps, strings.TrimPrefix(strings.ToUpper(cp), "CAP_"))
		})
	}, ResultFail)},
	{id: "5.4", title: "Keine privilegierten Container", sev: SevCritical, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.Privileged }, ResultFail)},
	{id: "5.5", title: "Keine sensiblen Host-Verzeichnisse beschreibbar eingebunden", sev: SevHigh, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return slices.ContainsFunc(c.Mounts, func(m MountFacts) bool { return m.RW && slices.Contains(sensitiveHostDirs, m.Source) })
		}, ResultFail)},
	{id: "5.6", title: "Kein SSH-Dienst in Containern", sev: SevInfo, eval: manual("manuell prüfen")},
	{id: "5.7", title: "Keine privilegierten Ports (unter 1024)", sev: SevLow, automated: true, eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
		return slices.ContainsFunc(c.Ports, func(p PortFacts) bool { return p.HostPort > 0 && p.HostPort < 1024 })
	}, ResultWarn)},
	{id: "5.8", title: "Nur nötige Ports veröffentlicht", sev: SevInfo, eval: func(f *HostFacts) (string, string) {
		n := 0
		for _, c := range f.Containers {
			n += len(c.Ports)
		}
		return ResultInfo, strconv.Itoa(n) + " veröffentlichte Ports – siehe Schwachstellen › Konfiguration"
	}},
	{id: "5.9", title: "Kein Netzwerk des Hosts geteilt", sev: SevHigh, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.NetworkMode == "host" }, ResultFail)},
	{id: "5.10", title: "Speicherlimit gesetzt", sev: SevMedium, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.Memory <= 0 }, ResultFail)},
	{id: "5.11", title: "CPU-Anteil begrenzt", sev: SevLow, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return c.CPUShares <= 0 && c.NanoCPUs <= 0 && c.CPUQuota <= 0
		}, ResultWarn)},
	{id: "5.12", title: "Root-Dateisystem schreibgeschützt", sev: SevLow, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return !c.ReadonlyRootfs }, ResultWarn)},
	{id: "5.13", title: "Eingehender Verkehr an eine Adresse gebunden", sev: SevHigh, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return slices.ContainsFunc(c.Ports, func(p PortFacts) bool { return p.HostIP == "" || p.HostIP == "0.0.0.0" || p.HostIP == "::" })
		}, ResultFail)},
	{id: "5.14", title: "Neustart-Richtlinie begrenzt", sev: SevLow, automated: true, eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
		return c.RestartPolicy == "always" || c.RestartPolicy == "unless-stopped" || (c.RestartPolicy == "on-failure" && c.RestartMax > 5)
	}, ResultWarn)},
	{id: "5.15", title: "Kein Prozessraum des Hosts geteilt", sev: SevHigh, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.PidMode == "host" }, ResultFail)},
	{id: "5.16", title: "Keine IPC des Hosts geteilt", sev: SevHigh, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.IpcMode == "host" }, ResultFail)},
	{id: "5.17", title: "Keine Geräte des Hosts direkt eingebunden", sev: SevMedium, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.Devices > 0 }, ResultWarn)},
	{id: "5.18", title: "ulimit nur bei Bedarf überschrieben", sev: SevInfo, eval: manual("manuell prüfen")},
	{id: "5.19", title: "Keine geteilte Mount-Propagation", sev: SevMedium, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return slices.ContainsFunc(c.Mounts, func(m MountFacts) bool { return m.Propagation == "shared" || m.Propagation == "rshared" })
		}, ResultFail)},
	{id: "5.20", title: "Kein UTS-Namensraum des Hosts geteilt", sev: SevMedium, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.UTSMode == "host" }, ResultFail)},
	{id: "5.21", title: "seccomp nicht abgeschaltet", sev: SevHigh, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return slices.ContainsFunc(c.SecurityOpt, func(s string) bool {
				return strings.Contains(s, "seccomp=unconfined") || strings.Contains(s, "seccomp:unconfined")
			})
		}, ResultFail)},
	{id: "5.22", title: "docker exec nicht mit --privileged", sev: SevInfo, eval: manual("manuell prüfen (Audit-Log des Hosts)")},
	{id: "5.23", title: "docker exec nicht als root", sev: SevInfo, eval: manual("manuell prüfen (Audit-Log des Hosts)")},
	{id: "5.24", title: "cgroup der Container bestätigt", sev: SevLow, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.CgroupParent != "" }, ResultWarn)},
	{id: "5.25", title: "Container können keine neuen Privilegien erlangen", sev: SevHigh, automated: true, eval: func(f *HostFacts) (string, string) {
		if v, _ := f.daemonSetting("no-new-privileges"); v == "true" {
			return ResultPass, "im Daemon gesetzt"
		}
		return containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			return !slices.ContainsFunc(c.SecurityOpt, func(s string) bool {
				return strings.HasPrefix(s, "no-new-privileges") && !strings.HasSuffix(s, "false")
			})
		}, ResultFail)(f)
	}, daemon: `"no-new-privileges": true`},
	{id: "5.26", title: "Gesundheit zur Laufzeit geprüft", sev: SevLow, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return !c.HasHealth }, ResultWarn)},
	{id: "5.27", title: "Aktuelle Images verwendet", sev: SevInfo, eval: manual("siehe Images › Updates")},
	{id: "5.28", title: "PIDs-Limit gesetzt", sev: SevMedium, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.PidsLimit <= 0 }, ResultFail)},
	{id: "5.29", title: "Nicht das Standard-Bridge-Netz", sev: SevLow, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return slices.Contains(c.Networks, "bridge") }, ResultWarn)},
	{id: "5.30", title: "User-Namespace des Hosts nicht geteilt", sev: SevMedium, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool { return c.UsernsMode == "host" }, ResultFail)},
	{id: "5.31", title: "Docker-Socket in keinem Container", sev: SevCritical, automated: true,
		eval: containerCheck(func(c ContainerFacts, _ *HostFacts) bool {
			if strings.Contains(c.Image, "con10er") {
				return false // the agent of CON10ER needs it
			}
			return slices.ContainsFunc(c.Mounts, func(m MountFacts) bool { return strings.HasSuffix(m.Source, "/docker.sock") })
		}, ResultFail)},
	// 6 Operations
	{id: "6.1", title: "Kein Wildwuchs an Images", sev: SevLow, automated: true, eval: func(f *HostFacts) (string, string) {
		used := len(f.Images)
		if f.AllImages > 0 && f.AllImages > 2*max(used, 1)+5 {
			return ResultWarn, fmt.Sprintf("%d Images, %d in Benutzung – aufräumen", f.AllImages, used)
		}
		return ResultPass, fmt.Sprintf("%d Images, %d in Benutzung", f.AllImages, used)
	}},
	{id: "6.2", title: "Kein Wildwuchs an Containern", sev: SevLow, automated: true, eval: func(f *HostFacts) (string, string) {
		if f.AllStopped > len(f.Containers)+5 {
			return ResultWarn, fmt.Sprintf("%d gestoppte Container", f.AllStopped)
		}
		return ResultPass, fmt.Sprintf("%d laufend, %d gestoppt", len(f.Containers), f.AllStopped)
	}},
}

func auditFix(path string) string {
	return "Audit-Regel anlegen, z. B. in /etc/audit/rules.d/docker.rules: -w " + path + " -k docker"
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// swarmChecks are listed but only apply in Swarm mode.
var swarmChecks = []struct{ id, title string }{
	{"7.1", "Swarm-Modus nur, wenn nötig"}, {"7.2", "Mindestanzahl Manager"}, {"7.3", "Swarm-Dienste an eine Adresse gebunden"},
	{"7.4", "Overlay-Netze verschlüsselt"}, {"7.5", "Secrets über Docker Secrets"}, {"7.6", "Autolock für Swarm-Manager"},
	{"7.7", "Autolock-Schlüssel erneuert"}, {"7.8", "Node-Zertifikate erneuert"}, {"7.9", "CA-Zertifikate erneuert"},
	{"7.10", "Verwaltungs- und Datenverkehr getrennt"},
}

// HostCheckCount is the number of recommendations the host check covers.
func HostCheckCount() int { return len(hostChecks) + len(swarmChecks) }

func sectionOf(id string) string {
	s, _, _ := strings.Cut(id, ".")
	return s
}

// EvaluateHost runs every check against the facts.
func EvaluateHost(f *HostFacts) []Finding {
	out := make([]Finding, 0, HostCheckCount())
	for _, c := range hostChecks {
		res, val := c.eval(f)
		sev := SevInfo
		switch res {
		case ResultFail:
			sev = c.sev
			if Rank(sev) < Rank(SevLow) {
				sev = SevLow
			}
		case ResultWarn:
			sev = SevLow
			if Rank(c.sev) >= Rank(SevHigh) {
				sev = SevMedium
			}
		}
		auto := c.automated
		d := Detail{Value: val, Fix: c.fix, Automated: &auto}
		if c.daemon != "" {
			d.After = []string{c.daemon}
			if d.Fix == "" {
				d.Fix = "In /etc/docker/daemon.json setzen und den Docker-Daemon neu starten."
			}
		}
		out = append(out, Finding{RuleID: c.id, Severity: sev, Title: c.title, Result: res, Section: sectionOf(c.id),
			Location: "CIS " + c.id, Fingerprint: c.id, Detail: d})
	}
	for _, c := range swarmChecks {
		res, val := ResultNA, "Swarm nicht aktiv"
		if f.Daemon.SwarmActive {
			res, val = ResultInfo, "manuell prüfen"
		}
		f := false
		out = append(out, Finding{RuleID: c.id, Severity: SevInfo, Title: c.title, Result: res, Section: "7", Location: "CIS " + c.id,
			Fingerprint: c.id, Detail: Detail{Value: val, Automated: &f}})
	}
	return out
}

// HostScore summarises host check results.
type HostScore struct {
	Pass    int `json:"pass"`
	Warn    int `json:"warn"`
	Fail    int `json:"fail"`
	Info    int `json:"info"`
	NA      int `json:"na"`
	Total   int `json:"total"`
	Percent int `json:"percent"`
	// Daemon counts the failed checks of section 2.
	DaemonFail int `json:"daemonFail"`
}

// ScoreHost counts results; Percent is passed of passed+warned+failed.
func ScoreHost(fs []Finding) HostScore {
	var s HostScore
	for _, f := range fs {
		s.Total++
		switch f.Result {
		case ResultPass:
			s.Pass++
		case ResultWarn:
			s.Warn++
		case ResultFail:
			s.Fail++
			if f.Section == "2" {
				s.DaemonFail++
			}
		case ResultNA:
			s.NA++
		default:
			s.Info++
		}
	}
	if d := s.Pass + s.Warn + s.Fail; d > 0 {
		s.Percent = s.Pass * 100 / d
	}
	return s
}
