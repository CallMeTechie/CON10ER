package compose

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

// HostAccess lists what a project gets of the host beyond an ordinary
// container: privileges, namespaces, devices and folders outside the folder
// of the stack. An empty list means that the containers are isolated. Paths
// are returned apart, they may be what the author asked for.
func (r *Runner) HostAccess(ctx context.Context, p Project) (access, paths []string, err error) {
	dir, args, err := r.prepare(p, false)
	if err != nil {
		return nil, nil, err
	}
	defer removeDir(dir)
	stdout, stderr, err := r.config(ctx, p, dir, args)
	if err != nil {
		return nil, nil, fmt.Errorf("compose config: %w: %s", err, strings.TrimSpace(stderr))
	}
	return hostAccess(stdout, r.stackDir(p.Name))
}

type accessService struct {
	cloudService
	Image             string            `json:"image"`
	UsernsMode        string            `json:"userns_mode"`
	Uts               string            `json:"uts"`
	Devices           []json.RawMessage `json:"devices"`
	DeviceCgroupRules []string          `json:"device_cgroup_rules"`
	Runtime           string            `json:"runtime"`
	CgroupParent      string            `json:"cgroup_parent"`
	VolumesFrom       []string          `json:"volumes_from"`
}

// imageRepository is an image reference without tag and digest.
func imageRepository(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	return ref
}

func hostAccess(raw []byte, stackDir string) (access, paths []string, err error) {
	var cfg struct {
		Services map[string]accessService `json:"services"`
		Volumes  map[string]cloudObject   `json:"volumes"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, nil, fmt.Errorf("compose config output: %w", err)
	}
	add := func(service, what string) { access = append(access, service+": "+what) }
	outside := func(p string) bool {
		p = path.Clean(p)
		return p != stackDir && !strings.HasPrefix(p, stackDir+"/")
	}
	for _, service := range sortedKeys(cfg.Services) {
		s := cfg.Services[service]
		// With the image: another one in the same place is a new grant.
		name := service + " (" + imageRepository(s.Image) + ")"
		if s.Privileged {
			add(name, "privileged")
		}
		switch m := s.NetworkMode; {
		case m == "host", strings.HasPrefix(m, "container:"):
			add(name, "network_mode: "+m)
		}
		for _, ns := range []struct{ key, mode string }{{"pid", s.Pid}, {"ipc", s.Ipc}, {"cgroup", s.Cgroup}, {"userns_mode", s.UsernsMode}, {"uts", s.Uts}} {
			if ns.mode == "host" || strings.HasPrefix(ns.mode, "container:") {
				add(name, ns.key+": "+ns.mode)
			}
		}
		for _, c := range s.CapAdd {
			if !cloudCaps[strings.TrimPrefix(strings.ToUpper(c), "CAP_")] {
				add(name, "cap_add: "+c)
			}
		}
		for _, o := range s.SecurityOpt {
			if !strings.HasPrefix(o, "no-new-privileges") {
				add(name, "security_opt: "+o)
			}
		}
		if len(s.Devices) > 0 || len(s.DeviceCgroupRules) > 0 {
			add(name, "devices")
		}
		if s.Deploy != nil && len(s.Deploy.Resources.Reservations.Devices) > 0 {
			add(name, "devices")
		}
		if s.Runtime != "" {
			add(name, "runtime: "+s.Runtime)
		}
		if s.CgroupParent != "" {
			add(name, "cgroup_parent")
		}
		for _, v := range s.VolumesFrom {
			if strings.HasPrefix(v, "container:") {
				add(name, "volumes_from: "+v)
			}
		}
		for _, h := range append(append([]hook{}, s.PostStart...), s.PreStop...) {
			if h.Privileged {
				add(name, "privileged")
			}
		}
		for _, v := range s.Volumes {
			switch v.Type {
			case "volume", "tmpfs", "":
			case "bind":
				if src := path.Clean(v.Source); strings.HasSuffix(src, "/docker.sock") || strings.HasSuffix(src, "/podman.sock") || src == "/" {
					add(name, "Bind-Mount "+src)
				} else if outside(src) {
					paths = append(paths, src)
				}
			default:
				add(name, "Mount vom Typ "+v.Type)
			}
		}
	}
	for _, name := range sortedKeys(cfg.Volumes) {
		// A named volume can be a folder of the host in disguise.
		if v := cfg.Volumes[name]; v.Driver != "" && v.Driver != "local" || len(v.DriverOpts) > 0 {
			access = append(access, "Volume "+name+": eigener Treiber oder driver_opts")
		}
	}
	sort.Strings(access)
	sort.Strings(paths)
	return access, paths, nil
}
