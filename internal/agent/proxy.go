package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// rule allows one method on paths matching re (API version prefix removed).
type rule struct {
	method string
	re     *regexp.Regexp
}

func r(method, pattern string) rule {
	return rule{method, regexp.MustCompile("^" + pattern + "$")}
}

const id = `[A-Za-z0-9][A-Za-z0-9_.:@/-]*`

// allowlist is the part of the Docker Engine API the server may use. Plugins,
// swarm init/join/leave/unlock and node removal are not reachable. Swarm
// objects (nodes, services, tasks, configs, secrets) are, so that an agent on a
// manager node serves a Swarm environment (M21); secret values cannot be read
// back through the Docker API at all.
var allowlist = []rule{
	r("GET", `/_ping`), r("HEAD", `/_ping`),
	r("GET", `/version`), r("GET", `/info`), r("GET", `/events`), r("GET", `/system/df`),

	r("GET", `/containers/json`), r("POST", `/containers/create`), r("POST", `/containers/prune`),
	r("GET", `/containers/`+id+`/(json|logs|stats|top|changes|archive)`),
	r("HEAD", `/containers/`+id+`/archive`), r("PUT", `/containers/`+id+`/archive`),
	r("POST", `/containers/`+id+`/(start|stop|restart|kill|pause|unpause|rename|update|wait|resize|exec|attach)`),
	r("DELETE", `/containers/`+id),

	r("POST", `/exec/`+id+`/(start|resize)`), r("GET", `/exec/`+id+`/json`),

	r("GET", `/images/json`), r("POST", `/images/create`), r("POST", `/images/prune`),
	r("GET", `/images/`+id+`/(json|history)`), r("POST", `/images/`+id+`/(tag|push)`),
	r("DELETE", `/images/`+id), r("POST", `/build`), r("POST", `/build/prune`),
	r("GET", `/distribution/`+id+`/json`),

	r("GET", `/networks`), r("POST", `/networks/create`), r("POST", `/networks/prune`),
	r("GET", `/networks/`+id), r("DELETE", `/networks/`+id),
	r("POST", `/networks/`+id+`/(connect|disconnect)`),

	r("GET", `/volumes`), r("POST", `/volumes/create`), r("POST", `/volumes/prune`),
	r("GET", `/volumes/`+id), r("DELETE", `/volumes/`+id),

	// Swarm (M21).
	r("GET", `/swarm`),
	r("GET", `/nodes`), r("GET", `/nodes/`+id), r("POST", `/nodes/`+id+`/update`),
	r("GET", `/services`), r("POST", `/services/create`), r("GET", `/services/`+id),
	r("POST", `/services/`+id+`/update`), r("DELETE", `/services/`+id), r("GET", `/services/`+id+`/logs`),
	r("GET", `/tasks`), r("GET", `/tasks/`+id), r("GET", `/tasks/`+id+`/logs`),
	r("GET", `/configs`), r("POST", `/configs/create`), r("GET", `/configs/`+id), r("DELETE", `/configs/`+id),
	r("GET", `/secrets`), r("POST", `/secrets/create`), r("GET", `/secrets/`+id), r("DELETE", `/secrets/`+id),
}

// serviceWrite matches the calls that define what swarm tasks run. A service
// spec can mount any host path, so they are refused where privileged
// containers are.
var serviceWrite = regexp.MustCompile(`^/services/(create|` + id + `/update)$`)

// ServiceWrite reports whether a call creates or changes a swarm service.
func ServiceWrite(method, path string) bool {
	if loc := versionPrefix.FindStringIndex(path); loc != nil {
		path = "/" + path[loc[1]:]
	}
	return method == http.MethodPost && serviceWrite.MatchString(path)
}

var versionPrefix = regexp.MustCompile(`^/v[0-9]+\.[0-9]+(/|$)`)

// Allowed reports whether a Docker API call may pass the agent.
func Allowed(method, path string) bool {
	if strings.Contains(path, "..") {
		return false
	}
	if loc := versionPrefix.FindStringIndex(path); loc != nil {
		path = "/" + path[loc[1]:]
	}
	for _, rl := range allowlist {
		if rl.method == method && rl.re.MatchString(path) {
			return true
		}
	}
	return false
}

// dockerProxy forwards allowed requests to the local Docker daemon. With
// denyPrivileged, container and exec definitions that could take over the
// host are rejected.
func dockerProxy(dockerHost string, denyPrivileged bool) (http.Handler, error) {
	u, err := url.Parse(dockerHost)
	if err != nil {
		return nil, err
	}
	var dial func(ctx context.Context, _, _ string) (net.Conn, error)
	switch u.Scheme {
	case "unix":
		sock := u.Path
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
	case "tcp":
		addr := u.Host
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}
	default:
		return nil, &url.Error{Op: "parse", URL: dockerHost, Err: errUnsupportedScheme}
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "docker"
			pr.Out.Host = "docker"
		},
		Transport: &http.Transport{
			DialContext:         dial,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
		},
		FlushInterval: -1,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !Allowed(req.Method, req.URL.Path) {
			http.Error(w, `{"message":"blocked by con10er-agent allowlist"}`, http.StatusForbidden)
			return
		}
		if denyPrivileged && ServiceWrite(req.Method, req.URL.Path) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"con10er-agent: Swarm-Services anlegen und ändern ist gesperrt, weil auf diesem Host privilegierte Container gesperrt sind (CON10ER_AGENT_DENY_PRIVILEGED)"}`))
			return
		}
		if denyPrivileged {
			if reason, err := checkPrivileged(req, sockPath(u)); err != nil || reason != "" {
				if err != nil {
					reason = "Anfrage konnte nicht geprüft werden"
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				msg, _ := json.Marshal(map[string]string{"message": "con10er-agent: " + reason +
					" – auf diesem Host sind privilegierte Container gesperrt (CON10ER_AGENT_DENY_PRIVILEGED)"})
				_, _ = w.Write(msg)
				return
			}
		}
		rp.ServeHTTP(w, req)
	}), nil
}

type schemeError string

func (e schemeError) Error() string { return string(e) }

const errUnsupportedScheme = schemeError("unsupported docker host scheme (use unix:// or tcp://)")
