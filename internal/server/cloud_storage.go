package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

// Disk space in CON10ER Cloud: Docker has no quota, so what a customer takes
// is measured. Above the limit there are no new images, deploys and stacks;
// what runs keeps running.

const (
	// cloudImageGrace is how long an image stays that no container uses, and
	// how long for a customer above the limit.
	cloudImageGrace     = 24 * time.Hour
	cloudImageGraceFull = time.Hour
	// cloudMeasureFull is the interval while a customer is above the limit.
	cloudMeasureFull = 10 * time.Minute
	cloudDiskNotice  = "disk_full"
)

// anonymousVolumeRE are the names Docker gives volumes without a name.
var anonymousVolumeRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

const cloudStorageText = "Dein Speicherplatz in der CON10ER Cloud ist aufgebraucht. Was läuft, läuft weiter; neue Images, Deploys und Stacks gehen erst wieder, " +
	"wenn du Platz geschaffen hast: Lösch Daten, Volumes oder Stacks, die du nicht mehr brauchst. Nach ein paar Minuten geht es weiter."

var errStorageFull = errStatus(http.StatusConflict, "storage_full", cloudStorageText)

// storageUse is what a tenant takes on all cloud hosts, and whether that is
// too much.
func (h *handlers) storageUse(ctx context.Context, tenantID string, set cloudConfig) (mb int64, full bool, err error) {
	list, err := h.opts.Store.ListCloudUse(store.Unscoped(ctx), tenantID)
	if err != nil {
		return 0, false, err
	}
	for _, u := range list {
		mb += u.DiskMB
	}
	return mb, set.TenantDiskMb > 0 && mb >= int64(set.TenantDiskMb), nil
}

// checkStorage refuses what needs more space for a tenant above the limit.
func (h *handlers) checkStorage(ctx context.Context, tenantID string) error {
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return err
	}
	_, full, err := h.storageUse(ctx, tenantID, set)
	if err != nil || !full {
		return err
	}
	h.cloud.keep.measureSoon.Store(true) // perhaps there is room again
	return errStorageFull
}

func (h *handlers) checkSlotStorage(ctx context.Context, e store.Environment) error {
	if !isSlot(e) {
		return nil
	}
	return h.checkStorage(ctx, e.TenantID)
}

// ---- hosts ----

// hostFull reports whether a cloud host is nearly full as last measured:
// nothing new goes there.
func (h *handlers) hostFull(hostEnvID string) bool {
	_, full := h.cloud.keep.fullHosts.Load(hostEnvID)
	return full
}

// checkHostDisk looks at the free space of a cloud host.
func (h *handlers) checkHostDisk(ctx context.Context, host store.CloudHost) {
	free, total, ok := h.cloudHostDisk(ctx, host.EnvID)
	if !ok {
		return
	}
	// 10 % of the disk, on large ones 20 GB.
	if free >= min(total/10, cloudMinFreeDisk) {
		h.cloud.keep.fullHosts.Delete(host.EnvID)
		return
	}
	h.cloud.keep.fullHosts.Store(host.EnvID, true)
	h.tellOperators(ctx, "host_disk:"+host.EnvID, "Ein Host der CON10ER Cloud ist fast voll",
		fmt.Sprintf("Auf %s sind nur noch %.1f von %.1f GB frei. Neue Stacks kommen dort nicht mehr hin, bis wieder Platz ist.",
			host.Name, float64(free)/(1<<30), float64(total)/(1<<30)),
		"host", host.Name, "free", fmt.Sprintf("%.1f", float64(free)/(1<<30)), "total", fmt.Sprintf("%.1f", float64(total)/(1<<30)))
}

func (h *handlers) cloudHostDisk(ctx context.Context, hostEnvID string) (free, total uint64, ok bool) {
	if h.opts.Cloud.Disk != nil {
		return h.opts.Cloud.Disk(hostEnvID)
	}
	if h.opts.Hub == nil {
		return 0, 0, false
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	st, err := h.opts.Hub.HostStats(sctx, hostEnvID)
	if err != nil || st.DiskTotalBytes == 0 {
		return 0, 0, false
	}
	return st.DiskTotalBytes - min(st.DiskUsedBytes, st.DiskTotalBytes), st.DiskTotalBytes, true
}

// ---- measuring ----

// measureTenants stores what every customer takes on a host: writable layers,
// every volume with their prefix (also of deleted stacks), anonymous volumes
// of their containers and the images they pulled.
func (h *handlers) measureTenants(ctx context.Context, slots []store.CloudSlot, containers []container.Summary, df client.DiskUsageResult, pulled []store.CloudImage, set cloudConfig) error {
	var errs []error
	size := map[string]int64{} // of containers and volumes by ID and name
	for _, x := range df.Containers.Items {
		size[x.ID] = max(x.SizeRw, 0)
	}
	for _, v := range df.Volumes.Items {
		if v.UsageData != nil {
			size[v.Name] = max(v.UsageData.Size, 0)
		}
	}
	images := map[string]image.Summary{}
	for _, i := range df.Images.Items {
		images[i.ID] = i
	}
	for _, s := range slots {
		mine := map[string]bool{}
		for _, v := range df.Volumes.Items {
			mine[v.Name] = strings.HasPrefix(v.Name, s.Prefix)
		}
		for _, x := range containers {
			if !strings.HasPrefix(x.Labels[docker.ComposeProjectLabel], s.Prefix) {
				continue
			}
			mine[x.ID] = true
			for _, m := range x.Mounts {
				if m.Type == "volume" && anonymousVolumeRE.MatchString(m.Name) {
					mine[m.Name] = true
				}
			}
		}
		var sum, shared int64
		for name, ok := range mine {
			if ok {
				sum += size[name]
			}
		}
		seen := map[string]bool{}
		for _, p := range pulled {
			i, ok := images[p.ImageID]
			if p.SlotEnvID != s.EnvID || !ok || seen[p.ImageID] {
				continue
			}
			seen[p.ImageID] = true
			// Layers that several images share count once.
			common := min(max(i.SharedSize, 0), i.Size)
			sum, shared = sum+i.Size-common, max(shared, common)
		}
		if err := h.opts.Store.SetCloudUse(ctx, s.EnvID, (sum+shared)>>20, time.Now()); err != nil {
			errs = append(errs, err)
		}
	}
	for _, s := range slots {
		mb, full, err := h.storageUse(ctx, s.TenantID, set)
		if err != nil || !full {
			errs = append(errs, err)
			if err == nil {
				h.cloud.keep.fullTenants.Delete(s.TenantID)
			}
			continue
		}
		if _, told := h.cloud.keep.fullTenants.LoadOrStore(s.TenantID, true); !told {
			h.tellStorageFull(ctx, s.TenantID, mb, set)
		}
	}
	return errors.Join(errs...)
}

func (h *handlers) tellStorageFull(ctx context.Context, tenantID string, mb int64, set cloudConfig) {
	c, err := h.opts.Store.GetCloudTenant(ctx, tenantID)
	if err != nil || c.State == store.CloudDeleted {
		return
	}
	h.tellOperators(ctx, "storage_full:"+tenantID, "Ein Kunde hat seinen Speicherplatz aufgebraucht",
		fmt.Sprintf("%s belegt %.1f von %.1f GB in der CON10ER Cloud. Neue Images, Deploys und Stacks lehnt CON10ER dort ab, was läuft, läuft weiter.",
			c.Name, float64(mb)/1024, float64(set.TenantDiskMb)/1024),
		"tenant", c.Name, "used", fmt.Sprintf("%.1f", float64(mb)/1024), "limit", fmt.Sprintf("%.1f", float64(set.TenantDiskMb)/1024))
	admins, err := h.tenantAdminUsers(ctx, tenantID)
	if err != nil {
		h.log.WarnContext(ctx, "cloud limit", "error", err)
	}
	for _, u := range admins {
		h.notice(ctx, u, tenantID, noticeCloud, cloudDiskNotice, map[string]any{"event": "storage_full", "message": cloudStorageText})
	}
}

// ---- images ----

// cleanCloudImages removes images from a host that a customer pulled and no
// longer uses. An image goes when the last customer who has it lets go.
func (h *handlers) cleanCloudImages(ctx context.Context, c *client.Client, host store.CloudHost, slots []store.CloudSlot, containers []container.Summary, set cloudConfig) error {
	pulled, err := h.opts.Store.ListCloudImages(ctx, host.EnvID)
	if err != nil {
		return err
	}
	used := map[string]bool{} // by slot and image
	busy := map[string]bool{} // slots where something is going on
	grace := map[string]time.Duration{}
	for _, s := range slots {
		for _, x := range containers {
			if strings.HasPrefix(x.Labels[docker.ComposeProjectLabel], s.Prefix) {
				used[s.EnvID+x.ImageID] = true
			}
		}
		stacks, err := h.opts.Store.ListStacks(ctx, s.EnvID)
		if err != nil {
			return err
		}
		busy[s.EnvID] = slices.ContainsFunc(stacks, func(st store.Stack) bool { return h.ops.busy(st.ID) })
		_, full, err := h.storageUse(ctx, s.TenantID, set)
		if err != nil {
			return err
		}
		grace[s.EnvID] = cloudImageGrace
		if full {
			grace[s.EnvID] = cloudImageGraceFull
		}
	}
	for _, p := range pulled {
		if used[p.SlotEnvID+p.ImageID] || busy[p.SlotEnvID] || time.Since(p.PulledAt) < grace[p.SlotEnvID] {
			continue
		}
		if err := h.opts.Store.DropCloudImage(ctx, p); err != nil {
			return err
		}
	}
	gone, err := h.opts.Store.UnusedHostImages(ctx, host.EnvID)
	if err != nil {
		return err
	}
	for _, id := range gone {
		if err := removeImage(ctx, c, id); err != nil {
			if !docker.IsConflict(err) { // something else on the host uses it
				h.log.WarnContext(ctx, "cloud image", "host", host.Name, "error", err)
			}
			continue
		}
		if err := h.opts.Store.DropHostImage(ctx, host.EnvID, id); err != nil {
			return err
		}
	}
	return nil
}

// removeImage removes an image with all its names, but never one that a
// container uses.
func removeImage(ctx context.Context, c *client.Client, id string) error {
	img, err := c.ImageInspect(ctx, id)
	if docker.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, ref := range slices.Concat(img.RepoTags, img.RepoDigests, []string{id}) {
		if _, err := c.ImageRemove(ctx, ref, client.ImageRemoveOptions{PruneChildren: true}); err != nil && !docker.IsNotFound(err) {
			return err
		}
	}
	return nil
}
