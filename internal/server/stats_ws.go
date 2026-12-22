package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
)

// containerStats is one sample sent to the browser.
type containerStats struct {
	At          time.Time `json:"at"`
	CPUPercent  float64   `json:"cpuPercent"`
	MemoryUsed  uint64    `json:"memoryUsedBytes"`
	MemoryLimit uint64    `json:"memoryLimitBytes"`
	NetRx       uint64    `json:"netRxBytes"`
	NetTx       uint64    `json:"netTxBytes"`
	BlockRead   uint64    `json:"blockReadBytes"`
	BlockWrite  uint64    `json:"blockWriteBytes"`
	Pids        uint64    `json:"pids"`
}

func toContainerStats(s *container.StatsResponse) containerStats {
	out := containerStats{At: s.Read, MemoryLimit: s.MemoryStats.Limit, Pids: s.PidsStats.Current}
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	cpus := float64(s.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpuDelta > 0 && sysDelta > 0 && cpus > 0 {
		out.CPUPercent = cpuDelta / sysDelta * cpus * 100
	}
	// Like `docker stats`: page cache that can be reclaimed is not "used".
	used := s.MemoryStats.Usage
	if v, ok := s.MemoryStats.Stats["inactive_file"]; ok && v < used {
		used -= v
	} else if v, ok := s.MemoryStats.Stats["total_inactive_file"]; ok && v < used {
		used -= v
	}
	out.MemoryUsed = used
	for _, n := range s.Networks {
		out.NetRx += n.RxBytes
		out.NetTx += n.TxBytes
	}
	for _, e := range s.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(e.Op) {
		case "read":
			out.BlockRead += e.Value
		case "write":
			out.BlockWrite += e.Value
		}
	}
	return out
}

// streamStats sends container statistics about once a second.
func (h *handlers) streamStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, err := requireEnv(ctx, auth.PermContainerRead, chi.URLParam(r, "envId")); err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	c, _, err := h.engine(ctx, chi.URLParam(r, "envId"))
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	insp, err := c.ContainerInspect(ctx, chi.URLParam(r, "containerId"), client.ContainerInspectOptions{})
	if err != nil {
		h.writeAPIError(w, r, dockerError(err))
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx = conn.CloseRead(context.WithoutCancel(ctx))

	res, err := c.ContainerStats(ctx, insp.Container.ID, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "stats unavailable")
		return
	}
	defer func() { _ = res.Body.Close() }()
	dec := json.NewDecoder(docker.Messages(res.Body))
	for {
		var s container.StatsResponse
		if err := dec.Decode(&s); err != nil {
			_ = conn.Close(websocket.StatusNormalClosure, "stats ended")
			return
		}
		b, _ := json.Marshal(toContainerStats(&s))
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := conn.Write(wctx, websocket.MessageText, b)
		cancel()
		if err != nil {
			return
		}
	}
}
