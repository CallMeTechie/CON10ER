package server

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
)

var imageRefRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,254}$`)

func (h *handlers) ListImages(ctx context.Context, req api.ListImagesRequestObject) (api.ListImagesResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermImageRead, req.EnvId); err != nil {
		return nil, err
	}
	c, _, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.ImageList(ctx, client.ImageListOptions{All: false})
	if err != nil {
		return nil, dockerError(err)
	}
	// Count users ourselves: the list API only reports it on request.
	users := map[string]int{}
	if cs, err := c.ContainerList(ctx, client.ContainerListOptions{All: true}); err == nil {
		for _, ct := range cs.Items {
			users[ct.ImageID]++
		}
	}
	out := make(api.ListImages200JSONResponse, 0, len(res.Items))
	for _, im := range res.Items {
		tags := []string{}
		for _, t := range im.RepoTags {
			if t != "<none>:<none>" {
				tags = append(tags, t)
			}
		}
		digests := im.RepoDigests
		out = append(out, api.ImageSummary{Id: im.ID, Tags: tags, Digests: &digests, SizeBytes: im.Size,
			Created: time.Unix(im.Created, 0).UTC(), Containers: users[im.ID], Dangling: ptr(len(tags) == 0)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}

func (h *handlers) PullImage(ctx context.Context, req api.PullImageRequestObject) (api.PullImageResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermImageManage, req.EnvId); err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(req.Body.Image)
	if !imageRefRe.MatchString(ref) || strings.Contains(ref, "..") {
		return nil, badRequest("Ungültige Image-Referenz")
	}
	c, e, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	rc, err := c.ImagePull(pctx, ref, client.ImagePullOptions{RegistryAuth: h.pullAuthFor(ctx, e.ID, ref)})
	if err != nil {
		h.audit(ctx, auditEntry{Action: "image.pull", ResourceType: "image", ResourceName: ref, EnvironmentID: e.ID, Outcome: "failure",
			Details: map[string]any{"error": cleanDockerMessage(err)}})
		return nil, errStatus(http.StatusBadGateway, "pull_failed", cleanDockerMessage(err))
	}
	defer func() { _ = rc.Close() }()
	status := "ok"
	for msg, err := range docker.Progress(pctx, rc) {
		if err != nil {
			return nil, errStatus(http.StatusBadGateway, "pull_failed", err.Error())
		}
		if msg.Error != nil {
			h.audit(ctx, auditEntry{Action: "image.pull", ResourceType: "image", ResourceName: ref, EnvironmentID: e.ID, Outcome: "failure",
				Details: map[string]any{"error": msg.Error.Message}})
			return nil, errStatus(http.StatusBadGateway, "pull_failed", msg.Error.Message)
		}
		if strings.HasPrefix(msg.Status, "Status:") {
			status = strings.TrimSpace(strings.TrimPrefix(msg.Status, "Status:"))
		}
	}
	_, _ = io.Copy(io.Discard, rc)
	h.audit(ctx, auditEntry{Action: "image.pull", ResourceType: "image", ResourceName: ref, EnvironmentID: e.ID, Outcome: "success"})
	return api.PullImage200JSONResponse{Image: ref, Status: status}, nil
}

func (h *handlers) RemoveImage(ctx context.Context, req api.RemoveImageRequestObject) (api.RemoveImageResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermImageManage, req.EnvId); err != nil {
		return nil, err
	}
	c, e, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	_, err = c.ImageRemove(ctx, req.ImageId, client.ImageRemoveOptions{Force: deref(req.Params.Force), PruneChildren: true})
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	h.audit(ctx, auditEntry{Action: "image.remove", ResourceType: "image", ResourceID: req.ImageId, EnvironmentID: e.ID, Outcome: outcome,
		Details: map[string]any{"force": deref(req.Params.Force)}})
	if err != nil {
		return nil, resourceError(err, "Image")
	}
	return api.RemoveImage204Response{}, nil
}

func resourceError(err error, what string) error {
	switch {
	case docker.IsNotFound(err):
		return errStatus(http.StatusNotFound, "not_found", what+" nicht gefunden")
	case docker.IsConflict(err):
		return errStatus(http.StatusConflict, "in_use", cleanDockerMessage(err))
	}
	return dockerError(err)
}

var builtinNetworks = map[string]bool{"bridge": true, "host": true, "none": true}

func (h *handlers) ListNetworks(ctx context.Context, req api.ListNetworksRequestObject) (api.ListNetworksResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermNetworkRead, req.EnvId); err != nil {
		return nil, err
	}
	c, _, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return nil, dockerError(err)
	}
	attached := map[string]int{}
	if cs, err := c.ContainerList(ctx, client.ContainerListOptions{All: true}); err == nil {
		for _, ct := range cs.Items {
			if ct.NetworkSettings == nil {
				continue
			}
			for _, ep := range ct.NetworkSettings.Networks {
				if ep != nil {
					attached[ep.NetworkID]++
				}
			}
		}
	}
	out := make(api.ListNetworks200JSONResponse, 0, len(res.Items))
	for _, n := range res.Items {
		subnets := []string{}
		for _, cfg := range n.IPAM.Config {
			if cfg.Subnet.IsValid() {
				subnets = append(subnets, cfg.Subnet.String())
			}
		}
		created := n.Created
		out = append(out, api.NetworkSummary{Id: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope, Internal: n.Internal,
			Subnets: &subnets, Containers: attached[n.ID], Builtin: builtinNetworks[n.Name],
			Stack: nonEmpty(n.Labels[docker.ComposeProjectLabel]), Created: &created})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *handlers) RemoveNetwork(ctx context.Context, req api.RemoveNetworkRequestObject) (api.RemoveNetworkResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermNetworkManage, req.EnvId); err != nil {
		return nil, err
	}
	c, e, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	name := req.NetworkId
	if res, ierr := c.NetworkInspect(ctx, req.NetworkId, client.NetworkInspectOptions{}); ierr == nil {
		name = res.Network.Name
	}
	if builtinNetworks[req.NetworkId] || builtinNetworks[name] {
		return nil, errStatus(http.StatusConflict, "builtin", "Eingebaute Netzwerke können nicht gelöscht werden")
	}
	_, err = c.NetworkRemove(ctx, req.NetworkId, client.NetworkRemoveOptions{})
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	h.audit(ctx, auditEntry{Action: "network.remove", ResourceType: "network", ResourceID: req.NetworkId, EnvironmentID: e.ID, Outcome: outcome})
	if err != nil {
		return nil, resourceError(err, "Netzwerk")
	}
	return api.RemoveNetwork204Response{}, nil
}

func (h *handlers) ListVolumes(ctx context.Context, req api.ListVolumesRequestObject) (api.ListVolumesResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermVolumeRead, req.EnvId); err != nil {
		return nil, err
	}
	c, _, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.VolumeList(ctx, client.VolumeListOptions{})
	if err != nil {
		return nil, dockerError(err)
	}
	used := map[string]bool{}
	if cs, err := c.ContainerList(ctx, client.ContainerListOptions{All: true}); err == nil {
		for _, ct := range cs.Items {
			for _, m := range ct.Mounts {
				if m.Name != "" {
					used[m.Name] = true
				}
			}
		}
	}
	out := make(api.ListVolumes200JSONResponse, 0, len(res.Items))
	for _, v := range res.Items {
		item := api.VolumeSummary{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, InUse: used[v.Name],
			Stack: nonEmpty(v.Labels[docker.ComposeProjectLabel]), SizeBytes: ptr(int64(-1))}
		if t, err := time.Parse(time.RFC3339, v.CreatedAt); err == nil {
			item.Created = &t
		}
		if v.UsageData != nil && v.UsageData.Size >= 0 {
			item.SizeBytes = ptr(v.UsageData.Size)
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *handlers) RemoveVolume(ctx context.Context, req api.RemoveVolumeRequestObject) (api.RemoveVolumeResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermVolumeManage, req.EnvId); err != nil {
		return nil, err
	}
	c, e, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	_, err = c.VolumeRemove(ctx, req.VolumeName, client.VolumeRemoveOptions{Force: deref(req.Params.Force)})
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	h.audit(ctx, auditEntry{Action: "volume.remove", ResourceType: "volume", ResourceID: req.VolumeName, ResourceName: req.VolumeName,
		EnvironmentID: e.ID, Outcome: outcome})
	if err != nil {
		return nil, resourceError(err, "Volume")
	}
	return api.RemoveVolume204Response{}, nil
}

func (h *handlers) PruneResources(ctx context.Context, req api.PruneResourcesRequestObject) (api.PruneResourcesResponseObject, error) {
	b := req.Body
	if b.Images {
		if _, err := requireEnv(ctx, auth.PermImageManage, req.EnvId); err != nil {
			return nil, err
		}
	}
	if b.Networks {
		if _, err := requireEnv(ctx, auth.PermNetworkManage, req.EnvId); err != nil {
			return nil, err
		}
	}
	if b.Volumes {
		if _, err := requireEnv(ctx, auth.PermVolumeManage, req.EnvId); err != nil {
			return nil, err
		}
	}
	if !b.Images && !b.Networks && !b.Volumes {
		return nil, badRequest("Nichts ausgewählt")
	}
	c, e, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	out, err := pruneHost(ctx, c, pruneOpts{images: b.Images, allImages: deref(b.AllImages), networks: b.Networks, volumes: b.Volumes})
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "resources.prune", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: "success", Details: map[string]any{"images": b.Images, "allImages": deref(b.AllImages),
			"networks": b.Networks, "volumes": b.Volumes, "imagesDeleted": out.ImagesDeleted, "networksDeleted": out.NetworksDeleted,
			"volumesDeleted": out.VolumesDeleted, "reclaimedBytes": out.SpaceReclaimedBytes}})
	return api.PruneResources200JSONResponse(out), nil
}

// pruneOpts selects what pruneHost removes.
type pruneOpts struct {
	containers, images, allImages, networks, volumes bool
}

// pruneHost removes unused resources of a Docker host.
func pruneHost(ctx context.Context, c *client.Client, o pruneOpts) (api.PruneResult, error) {
	var out api.PruneResult
	var reclaimed uint64
	if o.containers {
		r, err := c.ContainerPrune(ctx, client.ContainerPruneOptions{})
		if err != nil {
			return out, dockerError(err)
		}
		reclaimed += r.Report.SpaceReclaimed
	}
	if o.images {
		f := client.Filters{}
		if o.allImages {
			f = f.Add("dangling", "false")
		} else {
			f = f.Add("dangling", "true")
		}
		r, err := c.ImagePrune(ctx, client.ImagePruneOptions{Filters: f})
		if err != nil {
			return out, dockerError(err)
		}
		out.ImagesDeleted = len(r.Report.ImagesDeleted)
		reclaimed += r.Report.SpaceReclaimed
	}
	if o.networks {
		r, err := c.NetworkPrune(ctx, client.NetworkPruneOptions{})
		if err != nil {
			return out, dockerError(err)
		}
		out.NetworksDeleted = len(r.Report.NetworksDeleted)
	}
	if o.volumes {
		// Named volumes too: "unused" is what users expect from a cleanup button.
		r, err := c.VolumePrune(ctx, client.VolumePruneOptions{All: true})
		if err != nil {
			return out, dockerError(err)
		}
		out.VolumesDeleted = len(r.Report.VolumesDeleted)
		reclaimed += r.Report.SpaceReclaimed
	}
	out.SpaceReclaimedBytes = int64(reclaimed) //nolint:gosec // byte count fits
	return out, nil
}
