package cloudproxy

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/api/types/volume"

	"github.com/callmetechie/con10er/internal/docker"
)

// hostName stands in for everything that would describe the host.
const hostName = "CON10ER Cloud"

// version keeps what clients need to talk to the API.
func (c *call) version() error {
	var v system.VersionResponse
	if err := c.get("/version", nil, &v); err != nil {
		return err
	}
	return c.ok(system.VersionResponse{
		Platform: system.PlatformInfo{Name: hostName}, Version: v.Version,
		APIVersion: v.APIVersion, MinAPIVersion: v.MinAPIVersion, Os: v.Os, Arch: v.Arch,
	})
}

// info leaves out the size, load, addresses and plugins of the host.
func (c *call) info() error {
	var in system.Info
	if err := c.get("/info", nil, &in); err != nil {
		return err
	}
	return c.ok(system.Info{
		Name: hostName, OperatingSystem: hostName, OSType: in.OSType, Architecture: in.Architecture, ServerVersion: in.ServerVersion,
		LoggingDriver: "json-file", CgroupVersion: in.CgroupVersion, MemoryLimit: in.MemoryLimit, PidsLimit: in.PidsLimit,
		CPUCfsPeriod: in.CPUCfsPeriod, CPUCfsQuota: in.CPUCfsQuota, IndexServerAddress: in.IndexServerAddress,
		Swarm: swarm.Info{LocalNodeState: swarm.LocalNodeStateInactive},
	})
}

// usage has the answer of /system/df in both forms: lists (up to API 1.51)
// and objects.
type usage struct {
	Images         []image.Summary      `json:"Images,omitempty"`
	Containers     []container.Summary  `json:"Containers,omitempty"`
	Volumes        []volume.Volume      `json:"Volumes,omitempty"`
	ImageUsage     *image.DiskUsage     `json:"ImageUsage,omitempty"`
	ContainerUsage *container.DiskUsage `json:"ContainerUsage,omitempty"`
	VolumeUsage    *volume.DiskUsage    `json:"VolumeUsage,omitempty"`
}

// diskUsage measures the customer's own objects. The sums are counted again
// from them.
func (c *call) diskUsage() error {
	q := url.Values{"verbose": {"1"}} // without it Docker only answers with sums
	for _, t := range c.query["type"] {
		if t == "container" || t == "image" || t == "volume" {
			q.Add("type", t)
		}
	}
	var u usage
	if err := c.get("/system/df", q, &u); err != nil {
		return err
	}
	var err error
	if u.Images, err = c.keepImages(u.Images); err != nil {
		return err
	}
	u.Containers, u.Volumes = c.keepContainers(u.Containers), c.keepVolumes(u.Volumes)
	if iu := u.ImageUsage; iu != nil {
		items, err := c.keepImages(iu.Items)
		if err != nil {
			return err
		}
		*iu = image.DiskUsage{Items: items, TotalCount: int64(len(items))}
		for _, i := range items {
			iu.TotalSize += i.Size
		}
	}
	if cu := u.ContainerUsage; cu != nil {
		*cu = container.DiskUsage{Items: c.keepContainers(cu.Items)}
		cu.TotalCount = int64(len(cu.Items))
		for _, i := range cu.Items {
			cu.TotalSize += i.SizeRw
		}
	}
	if vu := u.VolumeUsage; vu != nil {
		*vu = volume.DiskUsage{Items: c.keepVolumes(vu.Items)}
		vu.TotalCount = int64(len(vu.Items))
		for _, v := range vu.Items {
			if v.UsageData != nil && v.UsageData.Size > 0 {
				vu.TotalSize += v.UsageData.Size
			}
		}
	}
	return c.ok(u)
}

// events passes on what happens to the customer's containers, networks and
// volumes.
func (c *call) events() error {
	f, err := c.filters("type", "event", "container", "network", "volume", "label")
	if err != nil {
		return err
	}
	q := filterQuery(f)
	for _, k := range []string{"since", "until"} {
		if v := c.query.Get(k); v != "" {
			q.Set(k, v)
		}
	}
	res, err := c.do(http.MethodGet, "/events", q, nil)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return c.relay(res)
	}
	defer func() { _ = res.Body.Close() }()
	c.w.Header().Set("Content-Type", "application/json")
	c.w.WriteHeader(http.StatusOK)
	out := flushWriter{c.w}
	out.flush()
	dec, enc := json.NewDecoder(docker.Messages(res.Body)), json.NewEncoder(out)
	for {
		var ev events.Message
		if err := dec.Decode(&ev); err != nil {
			return nil // the end of the stream, or the client is gone
		}
		if c.ownEvent(ev) {
			if err := enc.Encode(ev); err != nil {
				return nil
			}
		}
	}
}

func (c *call) ownEvent(ev events.Message) bool {
	name := ev.Actor.Attributes["name"]
	switch ev.Type {
	case events.ContainerEventType:
		return c.ownContainer(name, ev.Actor.Attributes)
	case events.NetworkEventType:
		return c.ownName(name)
	case events.VolumeEventType:
		return c.ownName(ev.Actor.ID)
	}
	return false
}
