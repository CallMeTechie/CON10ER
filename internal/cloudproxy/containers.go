package cloudproxy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
)

const (
	projectLabel = "com.docker.compose.project"
	roleLabel    = "io.con10er.role"
	// OwnerLabel is set by the filter on containers created with
	// Policy.System; its value is the customer's prefix. Customers cannot set
	// io.con10er.* labels.
	OwnerLabel = "io.con10er.cloud.owner"
)

var (
	idRE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,250}$`)
	// replaceRE is the name docker compose gives a container that replaces
	// another one: the first 12 digits of the old ID, "_" and the final name.
	replaceRE = regexp.MustCompile(`^[0-9a-f]{12}_`)
)

// ownName reports whether name (of a volume or network) belongs to the customer.
func (c *call) ownName(name string) bool {
	return len(name) > len(c.pol.Prefix) && strings.HasPrefix(name, c.pol.Prefix) && nameRE.MatchString(name)
}

// ownContainerName is ownName for containers, with compose's temporary names.
func (c *call) ownContainerName(name string) bool {
	return c.ownName(replaceRE.ReplaceAllString(name, ""))
}

func (c *call) ownProject(labels map[string]string) bool {
	return c.ownName(labels[projectLabel])
}

// ownContainer needs both name and project: neither can be given to a
// container of another customer through the filter.
func (c *call) ownContainer(name string, labels map[string]string) bool {
	if c.pol.System && labels[OwnerLabel] == c.pol.Prefix {
		return true
	}
	return c.ownContainerName(strings.TrimPrefix(name, "/")) && c.ownProject(labels) && !c.pol.Hidden.project(labels)
}

// container looks up a container of the customer. Callers go on with its ID.
func (c *call) container(ref string) (container.InspectResponse, error) {
	ct, err := c.anyContainer(ref)
	if err == nil && !c.ownContainer(ct.Name, ct.Config.Labels) {
		return container.InspectResponse{}, notFound("container", ref)
	}
	if err == nil {
		err = c.thaw(ct.Config.Labels, "")
	}
	return ct, err
}

func (c *call) anyContainer(ref string) (container.InspectResponse, error) {
	var ct container.InspectResponse
	if !refRE.MatchString(ref) {
		return ct, notFound("container", ref)
	}
	err := c.get("/containers/"+ref+"/json", nil, &ct)
	if errors.Is(err, errMissing) || err == nil && (ct.Config == nil || !idRE.MatchString(ct.ID)) {
		return container.InspectResponse{}, notFound("container", ref)
	}
	return ct, err
}

// containerStop stops or restarts a container within maxStopTime, whatever
// the request says or the container was created with.
func (c *call) containerStop() error {
	ct, err := c.container(c.route.ref)
	if err != nil {
		return err
	}
	q := c.pick("t", "signal")
	if !validStopSignal(q.Get("signal")) {
		return forbidden("dieses Signal beendet keinen Container")
	}
	own := ct.Config.StopTimeout
	if v := q.Get("t"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return forbidden("ungültige Wartezeit")
		}
		own = &n
	}
	if t := shortStop(own); t != own {
		q.Set("t", strconv.Itoa(*t))
	}
	return c.forward(c.r.Method, "/containers/"+ct.ID+"/"+c.route.action, q)
}

// systemContainer is container, for System also CON10ER's own containers
// (agent, server) that join networks of the customer for the edge proxy.
func (c *call) systemContainer(ref string) (container.InspectResponse, error) {
	ct, err := c.anyContainer(ref)
	if err != nil {
		return ct, err
	}
	if c.ownContainer(ct.Name, ct.Config.Labels) {
		return ct, nil
	}
	if role := ct.Config.Labels[roleLabel]; c.pol.System && (role == "agent" || role == "server") {
		return ct, nil
	}
	return container.InspectResponse{}, notFound("container", ref)
}

func (c *call) containerInspect() error {
	ct, err := c.systemContainer(c.route.ref)
	if err != nil {
		return err
	}
	ct.ResolvConfPath, ct.HostnamePath, ct.HostsPath, ct.LogPath = "", "", "", ""
	ct.Driver, ct.MountLabel, ct.ProcessLabel, ct.AppArmorProfile = "", "", "", ""
	ct.GraphDriver, ct.Storage = nil, nil
	hideSources(ct.Mounts)
	if ct.State != nil {
		ct.State.Pid = 0
		ct.State.Error = hostPath.ReplaceAllString(ct.State.Error, "…")
	}
	if ct.HostConfig != nil {
		ct.HostConfig.Runtime, ct.HostConfig.CgroupParent = "", ""
	}
	if ct.NetworkSettings != nil {
		ct.NetworkSettings.SandboxID, ct.NetworkSettings.SandboxKey = "", ""
	}
	return c.ok(ct)
}

// hideSources removes the host paths of volumes; their names stay.
func hideSources(mounts []container.MountPoint) {
	for i := range mounts {
		mounts[i].Source = ""
	}
}

// listFilters are the filters that say nothing about other containers.
// "before" and "since" would: they fail if the container does not exist.
var listFilters = []string{"id", "name", "label", "status", "health", "exited", "network", "volume", "ancestor", "expose"}

// filters reads the filters parameter in both forms Docker knows and keeps
// the allowed keys. Dropping one would widen a list, so others are refused.
func (c *call) filters(allowed ...string) (map[string][]string, error) {
	out := map[string][]string{}
	raw := c.query.Get("filters")
	if raw == "" {
		return out, nil
	}
	var in map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return nil, forbidden("ungültiger Filter")
	}
	for k, v := range in {
		if !contains(allowed, k) {
			return nil, forbidden("Filter %q ist nicht erlaubt", k)
		}
		var list []string
		if json.Unmarshal(v, &list) != nil {
			var set map[string]bool
			if err := json.Unmarshal(v, &set); err != nil {
				return nil, forbidden("ungültiger Filter")
			}
			for s, on := range set {
				if on {
					list = append(list, s)
				}
			}
		}
		out[k] = list
	}
	return out, nil
}

func contains(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

func filterQuery(f map[string][]string) url.Values {
	q := url.Values{}
	if len(f) > 0 {
		set := map[string]map[string]bool{}
		for k, list := range f {
			set[k] = map[string]bool{}
			for _, v := range list {
				set[k][v] = true
			}
		}
		raw, _ := json.Marshal(set)
		q.Set("filters", string(raw))
	}
	return q
}

// ownContainers lists containers of the customer.
func (c *call) ownContainers(q url.Values) ([]container.Summary, error) {
	var all []container.Summary
	if err := c.get("/containers/json", q, &all); err != nil {
		return nil, err
	}
	return c.keepContainers(all), nil
}

func (c *call) keepContainers(all []container.Summary) []container.Summary {
	out := make([]container.Summary, 0, len(all))
	for _, ct := range all {
		if len(ct.Names) > 0 && c.ownContainer(ct.Names[0], ct.Labels) {
			hideSources(ct.Mounts)
			out = append(out, ct)
		}
	}
	return out
}

func (c *call) containerList() error {
	f, err := c.filters(listFilters...)
	if err != nil {
		return err
	}
	q := filterQuery(f)
	for _, k := range []string{"all", "size"} {
		if v := c.query.Get(k); v != "" {
			q.Set(k, v)
		}
	}
	limit, _ := strconv.Atoi(c.query.Get("limit"))
	if limit > 0 {
		q.Set("all", "1") // what Docker does with a limit
	}
	list, err := c.ownContainers(q)
	if errors.Is(err, errMissing) {
		return forbidden("ungültiger Filter")
	}
	if err != nil {
		return err
	}
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return c.ok(list)
}

func (c *call) containerRemove() error {
	ct, err := c.container(c.route.ref)
	if err != nil {
		return err
	}
	// Anonymous volumes go with the last container that has them: nobody could
	// reach them any more, but they would take space.
	q := c.pick("force")
	if c.pol.KeepVolumes {
		return c.forward(http.MethodDelete, "/containers/"+ct.ID, q)
	}
	q.Set("v", "1")
	if err := c.forward(http.MethodDelete, "/containers/"+ct.ID, q); err != nil {
		return err
	}
	// Docker keeps those a container took over from the one before (compose
	// recreates containers like this). It refuses if they are still in use.
	for _, m := range ct.Mounts {
		if m.Type != mount.TypeVolume || !idRE.MatchString(m.Name) {
			continue
		}
		req, err := c.request(http.MethodDelete, "/volumes/"+m.Name, nil, nil)
		if err != nil {
			return err
		}
		res, err := c.transport.RoundTrip(req.WithContext(context.WithoutCancel(c.r.Context())))
		if err != nil {
			c.log.Warn("cloud proxy could not remove an anonymous volume", "tenant", c.pol.TenantID, "error", err)
			continue
		}
		_ = res.Body.Close()
	}
	return nil
}

func (c *call) containerRename() error {
	ct, err := c.container(c.route.ref)
	if err != nil {
		return err
	}
	name := strings.TrimPrefix(c.query.Get("name"), "/")
	if !c.ownContainerName(name) {
		return forbidden("dieser Containername ist nicht erlaubt")
	}
	return c.forward(http.MethodPost, "/containers/"+ct.ID+"/rename", url.Values{"name": {name}})
}

// archivePut passes a tar archive on without a size limit: Docker unpacks it
// inside the container as it arrives.
func (c *call) archivePut() error {
	ct, err := c.container(c.route.ref)
	if err != nil {
		return err
	}
	req, err := c.request(http.MethodPut, "/containers/"+ct.ID+"/archive", c.pick("path", "noOverwriteDirNonDir", "copyUIDGID"), c.r.Body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-tar")
	return c.send(req)
}

func (c *call) containerAttach() error {
	ct, err := c.container(c.route.ref)
	if err != nil {
		return err
	}
	return c.hijack("/containers/"+ct.ID+"/attach", c.pick("logs", "stream", "stdin", "stdout", "stderr"), "")
}

func (c *call) execCreate() error {
	ct, err := c.container(c.route.ref)
	if err != nil {
		return err
	}
	var in container.ExecCreateRequest
	if err := c.decode(&in); err != nil {
		return err
	}
	if in.Privileged {
		return forbidden("privilegierte Exec-Sitzungen sind nicht erlaubt")
	}
	return c.forwardJSON(http.MethodPost, "/containers/"+ct.ID+"/exec", nil, in)
}

// exec looks up an exec session and the container it belongs to.
func (c *call) exec() (container.ExecInspectResponse, error) {
	var ex container.ExecInspectResponse
	if !idRE.MatchString(c.route.ref) {
		return ex, notFound("exec instance", c.route.ref)
	}
	err := c.get("/exec/"+c.route.ref+"/json", nil, &ex)
	if errors.Is(err, errMissing) || err == nil && ex.ID != c.route.ref {
		return ex, notFound("exec instance", c.route.ref)
	}
	if err != nil {
		return ex, err
	}
	var ref *refusal
	if _, err := c.container(ex.ContainerID); errors.As(err, &ref) {
		return ex, notFound("exec instance", c.route.ref)
	} else if err != nil {
		return ex, err
	}
	return ex, nil
}

func (c *call) execInspect() error {
	ex, err := c.exec()
	if err != nil {
		return err
	}
	ex.Pid = 0
	return c.ok(ex)
}

func (c *call) execStart() error {
	ex, err := c.exec()
	if err != nil {
		return err
	}
	var in container.ExecStartRequest
	if err := c.decode(&in); err != nil {
		return err
	}
	if in.Detach {
		return c.forwardJSON(http.MethodPost, "/exec/"+ex.ID+"/start", nil, in)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return c.hijack("/exec/"+ex.ID+"/start", nil, string(raw))
}

func (c *call) execResize() error {
	ex, err := c.exec()
	if err != nil {
		return err
	}
	return c.forward(http.MethodPost, "/exec/"+ex.ID+"/resize", c.pick("h", "w"))
}
