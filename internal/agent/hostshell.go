package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// HostShellPath serves the host terminal over the tunnel (WebSocket).
const HostShellPath = "/_agent/hostshell"

// Defaults of the host terminal.
const (
	DefaultHostShellImage = "alpine:3.22"
	DefaultHostShellUser  = "root"
	hostShellLabel        = "con10er.hostshell"
)

var shellUserRE = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

// ValidShellUser reports whether name is acceptable as host shell user.
func ValidShellUser(name string) bool { return shellUserRE.MatchString(name) }

// TerminalInput is a message of the terminal protocol (client → shell);
// output travels as binary messages.
type TerminalInput struct {
	Type string `json:"type"` // input | resize
	Data string `json:"data,omitempty"`
	Cols uint   `json:"cols,omitempty"`
	Rows uint   `json:"rows,omitempty"`
}

// hostShellCommand enters all namespaces of the host's PID 1 and starts a
// login shell of the configured user there.
func (a *Agent) hostShellCommand() []string {
	if len(a.cfg.HostShellCommand) > 0 {
		return a.cfg.HostShellCommand
	}
	return []string{"nsenter", "-t", "1", "-m", "-u", "-i", "-n", "-p", "--", "su", "-l", a.cfg.HostShellUser}
}

func querySize(r *http.Request, name string, def, maxV uint) uint {
	n, err := strconv.ParseUint(r.URL.Query().Get(name), 10, 16)
	if err != nil || n == 0 || uint(n) > maxV {
		return def
	}
	return uint(n)
}

// serveHostShell runs a privileged helper container in the host's PID
// namespace, attaches to it with a TTY and removes it afterwards.
func (a *Agent) serveHostShell(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.HostShell {
		http.Error(w, "host shell disabled (CON10ER_AGENT_HOST_SHELL)", http.StatusForbidden)
		return
	}
	cols, rows := querySize(r, "cols", 80, 1000), querySize(r, "rows", 24, 500)
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(64 << 10)

	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	dc, err := client.New(client.WithHost(a.cfg.DockerHost))
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "docker client")
		return
	}
	defer func() { _ = dc.Close() }()

	id, att, err := a.startHostShell(ctx, dc, cols, rows)
	if id != "" {
		defer func() {
			rctx, rcancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer rcancel()
			if _, err := dc.ContainerRemove(rctx, id, client.ContainerRemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
				a.log.Warn("removing host shell container failed", "id", id, "err", err)
			}
		}()
	}
	if err != nil {
		a.log.Warn("host shell failed to start", "err", err)
		_ = conn.Close(websocket.StatusInternalError, truncateReason("start: "+err.Error()))
		return
	}
	defer att.Close()
	a.log.Info("host shell started", "container", id)

	readCtx, readCancel := context.WithCancel(context.Background())
	defer readCancel()
	outDone := make(chan struct{})
	inDone := make(chan struct{})
	go func() { // shell → server
		defer close(outDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := att.Reader.Read(buf)
			if n > 0 {
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				werr := conn.Write(wctx, websocket.MessageBinary, buf[:n])
				wcancel()
				if werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { // server → shell
		defer close(inDone)
		for {
			_, data, err := conn.Read(readCtx)
			if err != nil {
				return
			}
			var in TerminalInput
			if json.Unmarshal(data, &in) != nil {
				continue
			}
			switch in.Type {
			case "input":
				if _, err := io.WriteString(att.Conn, in.Data); err != nil {
					return
				}
			case "resize":
				if in.Cols > 0 && in.Rows > 0 && in.Cols <= 1000 && in.Rows <= 500 {
					_, _ = dc.ContainerResize(ctx, id, client.ContainerResizeOptions{Height: in.Rows, Width: in.Cols})
				}
			}
		}
	}()
	serverGone := false
	select {
	case <-outDone:
	case <-inDone:
		serverGone = true
	}
	att.Close()
	<-outDone

	reason := "session ended"
	wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wcancel()
	if !serverGone {
		wr := dc.ContainerWait(wctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
		select {
		case res := <-wr.Result:
			reason = fmt.Sprintf("exit %d", res.StatusCode)
		case err := <-wr.Error:
			a.log.Debug("waiting for host shell container failed", "err", err)
		}
		_ = conn.Close(websocket.StatusNormalClosure, reason)
	}
	a.log.Info("host shell ended", "container", id, "reason", reason)
}

func truncateReason(s string) string {
	if len(s) > 120 {
		return s[:120]
	}
	return s
}

// startHostShell creates, attaches and starts the helper container. It
// returns the container ID as soon as one exists, also on errors.
func (a *Agent) startHostShell(ctx context.Context, dc *client.Client, cols, rows uint) (string, client.HijackedResponse, error) {
	img := a.cfg.HostShellImage
	if _, err := dc.ImageInspect(ctx, img); err != nil {
		if !errdefs.IsNotFound(err) {
			return "", client.HijackedResponse{}, err
		}
		a.log.Info("pulling host shell image", "image", img)
		pctx, pcancel := context.WithTimeout(ctx, 10*time.Minute)
		defer pcancel()
		rc, err := dc.ImagePull(pctx, img, client.ImagePullOptions{})
		if err != nil {
			return "", client.HijackedResponse{}, err
		}
		for msg, err := range rc.JSONMessages(pctx) {
			if err != nil {
				_ = rc.Close()
				return "", client.HijackedResponse{}, err
			}
			if msg.Error != nil {
				_ = rc.Close()
				return "", client.HijackedResponse{}, fmt.Errorf("pull %s: %s", img, msg.Error.Message)
			}
		}
		_ = rc.Close()
	}
	res, err := dc.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: img, Cmd: a.hostShellCommand(), Tty: true, OpenStdin: true, StdinOnce: true,
			AttachStdin: true, AttachStdout: true, AttachStderr: true,
			Env:    []string{"TERM=xterm-256color"},
			Labels: map[string]string{hostShellLabel: "true"},
		},
		HostConfig: &container.HostConfig{
			Privileged: true, PidMode: "host",
			ConsoleSize: [2]uint{rows, cols},
		},
	})
	if err != nil {
		return "", client.HijackedResponse{}, err
	}
	att, err := dc.ContainerAttach(ctx, res.ID, client.ContainerAttachOptions{Stream: true, Stdin: true, Stdout: true, Stderr: true})
	if err != nil {
		return res.ID, client.HijackedResponse{}, err
	}
	if _, err := dc.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		att.Close()
		return res.ID, client.HijackedResponse{}, err
	}
	return res.ID, att.HijackedResponse, nil
}
