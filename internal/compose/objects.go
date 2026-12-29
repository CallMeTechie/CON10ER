package compose

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Objects are the names of the volumes and networks of a project on the host.
type Objects struct {
	Volumes, Networks []string
	// External are those of them the project uses but does not create.
	ExternalVolumes, ExternalNetworks []string
}

// Objects returns the volumes and networks a project names.
func (r *Runner) Objects(ctx context.Context, p Project) (Objects, error) {
	var out Objects
	dir, args, err := r.prepare(p, false)
	if err != nil {
		return out, err
	}
	defer removeDir(dir)
	stdout, stderr, err := r.config(ctx, p, dir, args)
	if err != nil {
		return out, fmt.Errorf("compose config: %w: %s", err, strings.TrimSpace(stderr))
	}
	type object struct {
		Name     string `json:"name"`
		External bool   `json:"external"`
	}
	var cfg struct {
		Volumes  map[string]object `json:"volumes"`
		Networks map[string]object `json:"networks"`
	}
	if err := json.Unmarshal(stdout, &cfg); err != nil {
		return out, fmt.Errorf("compose config output: %w", err)
	}
	names := func(m map[string]object, all, external *[]string) {
		for k, o := range m {
			if o.Name == "" {
				o.Name = k
			}
			*all = append(*all, o.Name)
			if o.External {
				*external = append(*external, o.Name)
			}
		}
		slices.Sort(*all)
		slices.Sort(*external)
	}
	names(cfg.Volumes, &out.Volumes, &out.ExternalVolumes)
	names(cfg.Networks, &out.Networks, &out.ExternalNetworks)
	return out, nil
}
