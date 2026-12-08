package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// maxInspectBody bounds the request bodies the agent inspects.
const maxInspectBody = 4 << 20

var (
	createPath = regexp.MustCompile(`^(/v[0-9]+\.[0-9]+)?/containers/create$`)
	execPath   = regexp.MustCompile(`^(/v[0-9]+\.[0-9]+)?/containers/[^/]+/exec$`)
)

// dangerousCaps give a container control over the host.
var dangerousCaps = map[string]bool{"ALL": true, "SYS_ADMIN": true}

type createBody struct {
	HostConfig struct {
		Privileged  bool
		PidMode     string
		IpcMode     string
		NetworkMode string
		UsernsMode  string
		CapAdd      []string
		Binds       []string
		Mounts      []struct {
			Type   string
			Source string
		}
	}
}

type execBody struct {
	Privileged bool
}

// sockPath returns the Unix socket path of the Docker host, if any.
func sockPath(u *url.URL) string {
	if u.Scheme == "unix" {
		return path.Clean(u.Path)
	}
	return ""
}

// checkPrivileged inspects container create and exec requests. It returns a
// German reason when the request must be refused, and restores the body.
func checkPrivileged(req *http.Request, dockerSock string) (string, error) {
	if req.Method != http.MethodPost {
		return "", nil
	}
	isCreate, isExec := createPath.MatchString(req.URL.Path), execPath.MatchString(req.URL.Path)
	if !isCreate && !isExec {
		return "", nil
	}
	if req.Body == nil {
		return "", nil
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, maxInspectBody+1))
	_ = req.Body.Close()
	if err != nil {
		return "", err
	}
	if len(raw) > maxInspectBody {
		return "Anfrage zu groß", nil
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))
	req.ContentLength = int64(len(raw))
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", nil
	}
	if isExec {
		var b execBody
		if err := json.Unmarshal(raw, &b); err != nil {
			return "", err
		}
		if b.Privileged {
			return "privilegierte Exec-Sitzungen sind nicht erlaubt", nil
		}
		return "", nil
	}
	var b createBody
	if err := json.Unmarshal(raw, &b); err != nil {
		return "", err
	}
	return deniedReason(b, dockerSock), nil
}

func deniedReason(b createBody, dockerSock string) string {
	hc := b.HostConfig
	if hc.Privileged {
		return "Privileged ist nicht erlaubt"
	}
	for name, mode := range map[string]string{"PidMode": hc.PidMode, "IpcMode": hc.IpcMode, "NetworkMode": hc.NetworkMode, "UsernsMode": hc.UsernsMode} {
		if strings.EqualFold(mode, "host") {
			return fmt.Sprintf("%s=host ist nicht erlaubt", name)
		}
	}
	for _, c := range hc.CapAdd {
		c = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(c)), "CAP_")
		if dangerousCaps[c] {
			return fmt.Sprintf("CapAdd %s ist nicht erlaubt", c)
		}
	}
	for _, bind := range hc.Binds {
		src, _, _ := strings.Cut(bind, ":")
		if r := forbiddenSource(src, dockerSock); r != "" {
			return r
		}
	}
	for _, m := range hc.Mounts {
		if m.Type != "" && !strings.EqualFold(m.Type, "bind") {
			continue
		}
		if r := forbiddenSource(m.Source, dockerSock); r != "" {
			return r
		}
	}
	return ""
}

// forbiddenSource refuses bind mounts of the host's root file system and of
// the Docker socket. Named volumes (no leading slash) are fine.
func forbiddenSource(src, dockerSock string) string {
	if !strings.HasPrefix(src, "/") {
		return ""
	}
	p := path.Clean(src)
	switch {
	case p == "/":
		return "das Einbinden von / ist nicht erlaubt"
	case p == "/var/run/docker.sock" || p == "/run/docker.sock" || (dockerSock != "" && p == dockerSock),
		p == "/var/run" || p == "/run":
		return "das Einbinden des Docker-Sockets ist nicht erlaubt"
	}
	return ""
}
