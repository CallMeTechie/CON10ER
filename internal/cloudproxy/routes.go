package cloudproxy

import (
	"regexp"
	"strings"
)

// route is a request path taken apart.
type route struct {
	version string // "/v1.51" or ""
	ref     string // name or ID in the path, "" for lists
	action  string
}

type handler func(*call) error

// routes are all calls that exist for customers. "{ref}" is one path segment,
// "{image}" is an image name with slashes. Left out on purpose: build, commit,
// export, load, push, tag, removing images (shared with others), prune, update
// (raises limits), top (runs ps on the host), attach over WebSocket, plugins
// and Swarm.
var routes = map[string]handler{
	"GET /_ping": (*call).ping, "HEAD /_ping": (*call).ping,
	"GET /version": (*call).version, "GET /info": (*call).info,
	"GET /events": (*call).events, "GET /system/df": (*call).diskUsage,

	"GET /containers/json":          (*call).containerList,
	"POST /containers/create":       (*call).containerCreate,
	"DELETE /containers/{ref}":      (*call).containerRemove,
	"GET /containers/{ref}/json":    (*call).containerInspect,
	"GET /containers/{ref}/logs":    onContainer("follow", "stdout", "stderr", "since", "until", "timestamps", "tail", "details"),
	"GET /containers/{ref}/stats":   onContainer("stream", "one-shot"),
	"GET /containers/{ref}/archive": onContainer("path"), "HEAD /containers/{ref}/archive": onContainer("path"),
	"PUT /containers/{ref}/archive":   (*call).archivePut,
	"POST /containers/{ref}/start":    onContainer(),
	"POST /containers/{ref}/stop":     onContainer("t", "signal"),
	"POST /containers/{ref}/restart":  onContainer("t", "signal"),
	"POST /containers/{ref}/kill":     onContainer("signal"),
	"POST /containers/{ref}/pause":    onContainer(),
	"POST /containers/{ref}/unpause":  onContainer(),
	"POST /containers/{ref}/wait":     onContainer("condition"),
	"POST /containers/{ref}/resize":   onContainer("h", "w"),
	"POST /containers/{ref}/rename":   (*call).containerRename,
	"POST /containers/{ref}/attach":   (*call).containerAttach,
	"POST /containers/{ref}/exec":     (*call).execCreate,
	"POST /exec/{ref}/start":          (*call).execStart,
	"POST /exec/{ref}/resize":         (*call).execResize,
	"GET /exec/{ref}/json":            (*call).execInspect,
	"GET /images/json":                (*call).imageList,
	"POST /images/create":             (*call).imagePull,
	"GET /images/{image}/json":        (*call).imageInspect,
	"GET /images/{image}/history":     (*call).imageHistory,
	"GET /distribution/{image}/json":  (*call).distribution,
	"GET /networks":                   (*call).networkList,
	"POST /networks/create":           (*call).networkCreate,
	"GET /networks/{ref}":             (*call).networkInspect,
	"DELETE /networks/{ref}":          (*call).networkRemove,
	"POST /networks/{ref}/connect":    (*call).networkConnect,
	"POST /networks/{ref}/disconnect": (*call).networkDisconnect,
	"GET /volumes":                    (*call).volumeList,
	"POST /volumes/create":            (*call).volumeCreate,
	"GET /volumes/{ref}":              (*call).volumeInspect,
	"DELETE /volumes/{ref}":           (*call).volumeRemove,
}

var (
	// versionRE are the API versions the checks were written for. Older ones
	// know other spellings of the same settings (1.44 is also the oldest that
	// current Docker versions accept).
	versionRE = regexp.MustCompile(`^v1\.(4[4-9]|[5-9][0-9])$`)
	segmentRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:@+-]*$`)
	refRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
)

// match finds the handler of a request, nil if there is none. escaped is the
// path as sent: no name of Docker needs escapes, so any "%" is refused rather
// than decoded.
func match(method, escaped string) (route, handler) {
	rest, ok := strings.CutPrefix(escaped, "/")
	if !ok || len(escaped) > 1024 {
		return route{}, nil
	}
	seg := strings.Split(rest, "/")
	var rt route
	if versionRE.MatchString(seg[0]) {
		rt.version, seg = "/"+seg[0], seg[1:]
	}
	for _, s := range seg {
		if !segmentRE.MatchString(s) {
			return route{}, nil
		}
	}
	if len(seg) == 0 {
		return route{}, nil
	}
	if h := routes[method+" /"+strings.Join(seg, "/")]; h != nil {
		return rt, h
	}
	kind, last := seg[0], seg[len(seg)-1]
	switch {
	case (kind == "images" || kind == "distribution") && len(seg) >= 3:
		rt.ref, rt.action = strings.Join(seg[1:len(seg)-1], "/"), last
		return rt, routes[method+" /"+kind+"/{image}/"+last]
	case len(seg) == 2 && refRE.MatchString(seg[1]):
		rt.ref = seg[1]
		return rt, routes[method+" /"+kind+"/{ref}"]
	case len(seg) == 3 && refRE.MatchString(seg[1]):
		rt.ref, rt.action = seg[1], last
		return rt, routes[method+" /"+kind+"/{ref}/"+last]
	}
	return route{}, nil
}

// onContainer forwards an action to a container of the customer with the named
// query parameters.
func onContainer(params ...string) handler {
	return func(c *call) error {
		ct, err := c.container(c.route.ref)
		if err != nil {
			return err
		}
		return c.forward(c.r.Method, "/containers/"+ct.ID+"/"+c.route.action, c.pick(params...))
	}
}

func (c *call) ping() error { return c.forward(c.r.Method, "/_ping", nil) }
