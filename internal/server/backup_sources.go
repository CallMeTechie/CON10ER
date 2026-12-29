package server

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// forbiddenBindSources are host paths that are never backed up even if a
// stack mounts them: system and runtime directories, the Docker socket.
var forbiddenBindSources = []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/var/lib/docker", "/boot"}

func bindSourceAllowed(p string) bool {
	p = path.Clean(p)
	if p == "/" || !strings.HasPrefix(p, "/") || strings.HasSuffix(p, ".sock") {
		return false
	}
	for _, d := range forbiddenBindSources {
		if p == d || strings.HasPrefix(p, d+"/") {
			return false
		}
	}
	return true
}

// bindLabel writes a bind mount source relative to the stack directory
// (./uploads) where possible.
func bindLabel(source, workingDir string) string {
	if workingDir != "" {
		if rest, ok := strings.CutPrefix(source, strings.TrimSuffix(workingDir, "/")+"/"); ok {
			return "./" + rest
		}
	}
	return source
}

// stackBindMounts lists the bind mounts of a stack's containers that may be
// backed up.
func (h *handlers) stackBindMounts(ctx context.Context, envID string, st store.Stack) ([]api.BackupBindMount, error) {
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		return nil, err
	}
	list, err := h.backupHost(c).ProjectBindMounts(ctx, st.Name)
	if err != nil {
		return nil, dockerError(err)
	}
	out := []api.BackupBindMount{}
	for _, m := range list {
		if !bindSourceAllowed(m.Source) {
			continue
		}
		svcs := m.Services
		if svcs == nil {
			svcs = []string{}
		}
		out = append(out, api.BackupBindMount{Source: m.Source, Label: bindLabel(m.Source, m.WorkingDir), Destination: m.Destination,
			Services: svcs})
	}
	return out, nil
}

func (h *handlers) ListBackupBindMounts(ctx context.Context, req api.ListBackupBindMountsRequestObject) (api.ListBackupBindMountsResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermBackupManage, req.Params.EnvironmentId); err != nil {
		return nil, err
	}
	st, err := h.stackInEnv(ctx, req.Params.EnvironmentId, req.Params.StackId)
	if err != nil {
		return nil, err
	}
	list, err := h.stackBindMounts(ctx, req.Params.EnvironmentId, st)
	if err != nil {
		return nil, err
	}
	return api.ListBackupBindMounts200JSONResponse(list), nil
}

// snapshotSize is the size of the data in a snapshot (bytes processed).
func snapshotSize(s store.BackupSnapshot) *int64 {
	if s.Summary == "" {
		return nil
	}
	var sum struct {
		TotalBytesProcessed int64 `json:"total_bytes_processed"`
	}
	if json.Unmarshal([]byte(s.Summary), &sum) != nil {
		return nil
	}
	return &sum.TotalBytesProcessed
}

func (h *handlers) GetBackupOverview(ctx context.Context, _ api.GetBackupOverviewRequestObject) (api.GetBackupOverviewResponseObject, error) {
	p, err := requireBackupRead(ctx)
	if err != nil {
		return nil, err
	}
	envs, err := h.envsWith(ctx, p, auth.PermBackupRead)
	if err != nil {
		return nil, err
	}
	visible := func(env string) bool { return envs == nil || slices.Contains(envs, env) }
	out := api.BackupOverview{}
	pols, err := h.opts.Store.ListBackupPolicies(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, pol := range pols {
		if !visible(pol.EnvironmentID) {
			continue
		}
		out.Policies++
		if sources, _, _ := decodePolicyParts(pol); isDatabasePolicy(sources) {
			out.BuiltinPolicies++
		}
	}
	since := time.Now().Add(-24 * time.Hour)
	list, err := h.opts.Store.ListJobs(ctx, store.JobFilter{EnvironmentIDs: envs, Type: jobBackup, Limit: 1000})
	if err != nil {
		return nil, err
	}
	for _, j := range list {
		if j.FinishedAt == nil || j.FinishedAt.Before(since) {
			continue
		}
		switch j.Status {
		case store.JobSucceeded:
			var res backupResult
			if json.Unmarshal([]byte(j.Result), &res) == nil && res.Skipped {
				out.Skipped24h++
			} else {
				out.Succeeded24h++
			}
		case store.JobFailed:
			out.Failed24h++
		}
	}
	repos, err := h.opts.Store.ListBackupRepositories(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range repos {
		snaps, _ := h.opts.Store.ListBackupSnapshots(ctx, store.BackupSnapshotFilter{RepositoryID: r.ID, EnvironmentIDs: envs})
		out.Snapshots += len(snaps)
		if len(snaps) > 0 {
			out.Repositories++
		}
		ar := toAPIBackupRepo(r, 0, 0)
		if u := ar.Usage; u != nil && u.UsedBytes != nil {
			out.UsedBytes += *u.UsedBytes
			if u.TotalBytes != nil && *u.TotalBytes > 0 && float64(*u.UsedBytes) > 0.8*float64(*u.TotalBytes) {
				out.RepositoriesOver80++
			}
		}
	}
	if _, ok := h.cloudClient(ctx); !ok {
		out.Database = ptr(h.databaseInfo(ctx))
	}
	return api.GetBackupOverview200JSONResponse(out), nil
}
