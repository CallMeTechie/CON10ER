package cloudproxy

import (
	"net/http"
	"slices"
)

// Objects names Compose projects and volumes, with the prefix.
type Objects struct {
	Projects, Volumes []string
}

func (o Objects) project(labels map[string]string) bool {
	p := labels[projectLabel]
	return p != "" && slices.Contains(o.Projects, p)
}

func (o Objects) volume(name string) bool { return slices.Contains(o.Volumes, name) }

// thaw refuses to change something of a project or a volume that is frozen.
func (c *call) thaw(labels map[string]string, volume string) error {
	if c.r.Method == http.MethodGet || c.r.Method == http.MethodHead || !c.pol.Frozen.project(labels) && !c.pol.Frozen.volume(volume) {
		return nil
	}
	return &refusal{http.StatusConflict, c.pol.FrozenText}
}
