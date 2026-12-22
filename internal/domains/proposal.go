// Package domains distributes the domain of a project (Compose stack) over
// its services (M26): which service answers on the main domain, which get a
// subdomain or a path, which stay internal and which need a TCP port. It
// also edits the Compose file (host ports that are no longer needed) and
// checks whether a hostname points to GateControl (DNS).
package domains

import (
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Mode says how a service is reachable.
type Mode string

// Modes of a service.
const (
	ModeMain      Mode = "main"
	ModeSubdomain Mode = "subdomain"
	ModePath      Mode = "path"
	ModeInternal  Mode = "internal"
	ModeTCP       Mode = "tcp"
)

// ValidMode reports whether m is a known mode.
func ValidMode(m Mode) bool {
	switch m {
	case ModeMain, ModeSubdomain, ModePath, ModeInternal, ModeTCP:
		return true
	}
	return false
}

// Kinds of services the proposal recognises.
const (
	KindWeb      = "web"
	KindAPI      = "api"
	KindAdmin    = "admin"
	KindDatabase = "database"
	KindCache    = "cache"
	KindQueue    = "queue"
	KindSearch   = "search"
	KindMQTT     = "mqtt"
	KindMail     = "mail"
	KindGame     = "game"
	KindWorker   = "worker"
	KindOther    = "other"
)

// Reason explains a choice: a code with parameters for translations and the
// German text for the assistant and the API.
type Reason struct {
	Code   string
	Params map[string]string
	Text   string
}

// Choice is the proposal (or the decision) for one service.
type Choice struct {
	Service string
	Image   string
	Kind    string
	Mode    Mode
	// Port is the port in the container the gateway forwards to.
	Port int
	// Label is the subdomain label (api for api.shop.example.de) of
	// subdomain and TCP routes.
	Label string
	// Path is the path prefix of path routes (/api).
	Path string
	// StripPrefix removes Path before forwarding (path routes only).
	StripPrefix bool
	// EntryPort is the public port of TCP routes on GateControl.
	EntryPort int
	// TLS of a TCP route: GateControl terminates TLS with a certificate
	// (contract V0.2); false forwards TCP as it is.
	TLS bool
	// BackendHTTPS: the service speaks HTTPS itself.
	BackendHTTPS bool
	RouteLogin   bool
	IPAllow      []string
	Reason       Reason
	// HTTPPorts are the ports that may serve HTTP (for the port choice).
	HTTPPorts []int
	// Alternative is a second sensible mode (e.g. path /api), "" if none.
	Alternative Mode
	// UDP is true when the service only publishes UDP ports: those cannot be
	// routed and stay published.
	UDP bool
	// Aliases are more hostnames of a main or subdomain route (e.g.
	// www.example.de, example.com); RedirectAliases sends them with 301 to
	// the hostname of the service.
	Aliases         []string
	RedirectAliases bool
}

// Options of a proposal.
type Options struct {
	// ClientIP is the address of the person asking; admin tools get an IP
	// allow list with it (when it is a public address).
	ClientIP string
}

// imageName returns the last path element of an image without tag and digest
// ("ghcr.io/acme/shop-api:1.2" -> "shop-api").
func imageName(image string) string {
	ref, _, _ := strings.Cut(image, "@")
	if i := strings.LastIndexByte(ref, ':'); i > strings.LastIndexByte(ref, '/') {
		ref = ref[:i]
	}
	if i := strings.LastIndexByte(ref, '/'); i >= 0 {
		ref = ref[i+1:]
	}
	return strings.ToLower(ref)
}

// imageTag returns the tag of an image ("" without).
func imageTag(image string) string {
	ref, _, _ := strings.Cut(image, "@")
	if i := strings.LastIndexByte(ref, ':'); i > strings.LastIndexByte(ref, '/') {
		return strings.ToLower(ref[i+1:])
	}
	return ""
}

// known describes an image family.
type known struct {
	kind  string
	label string // what it is, for the reason ("Datenbank", "Cache")
	port  int    // default port
	// http is the port of a web interface (0: none).
	http int
	// sub is the suggested subdomain label of admin tools.
	sub string
}

var knownImages = map[string]known{
	"postgres": {kind: KindDatabase, label: "Datenbank", port: 5432}, "postgis": {kind: KindDatabase, label: "Datenbank", port: 5432},
	"timescaledb": {kind: KindDatabase, label: "Datenbank", port: 5432}, "pgvector": {kind: KindDatabase, label: "Datenbank", port: 5432},
	"mysql": {kind: KindDatabase, label: "Datenbank", port: 3306}, "mariadb": {kind: KindDatabase, label: "Datenbank", port: 3306},
	"percona": {kind: KindDatabase, label: "Datenbank", port: 3306}, "mongo": {kind: KindDatabase, label: "Datenbank", port: 27017},
	"mongodb": {kind: KindDatabase, label: "Datenbank", port: 27017}, "mongodb-community-server": {kind: KindDatabase, label: "Datenbank", port: 27017},
	"couchdb": {kind: KindDatabase, label: "Datenbank", port: 5984}, "cockroach": {kind: KindDatabase, label: "Datenbank", port: 26257},
	"influxdb": {kind: KindDatabase, label: "Datenbank", port: 8086}, "clickhouse-server": {kind: KindDatabase, label: "Datenbank", port: 9000},
	"cassandra": {kind: KindDatabase, label: "Datenbank", port: 9042}, "mssql-server": {kind: KindDatabase, label: "Datenbank", port: 1433},
	"neo4j": {kind: KindDatabase, label: "Datenbank", port: 7687}, "surrealdb": {kind: KindDatabase, label: "Datenbank", port: 8000},
	"redis": {kind: KindCache, label: "Cache", port: 6379}, "valkey": {kind: KindCache, label: "Cache", port: 6379},
	"keydb": {kind: KindCache, label: "Cache", port: 6379}, "dragonfly": {kind: KindCache, label: "Cache", port: 6379},
	"memcached": {kind: KindCache, label: "Cache", port: 11211}, "redis-stack-server": {kind: KindCache, label: "Cache", port: 6379},
	"rabbitmq": {kind: KindQueue, label: "Message-Broker", port: 5672}, "nats": {kind: KindQueue, label: "Message-Broker", port: 4222},
	"kafka": {kind: KindQueue, label: "Message-Broker", port: 9092}, "zookeeper": {kind: KindQueue, label: "Koordinationsdienst", port: 2181},
	"elasticsearch": {kind: KindSearch, label: "Suchindex", port: 9200}, "opensearch": {kind: KindSearch, label: "Suchindex", port: 9200},
	"meilisearch": {kind: KindSearch, label: "Suchindex", port: 7700}, "solr": {kind: KindSearch, label: "Suchindex", port: 8983},
	"typesense": {kind: KindSearch, label: "Suchindex", port: 8108},
	"mosquitto": {kind: KindMQTT, label: "MQTT", port: 1883}, "eclipse-mosquitto": {kind: KindMQTT, label: "MQTT", port: 1883},
	"emqx": {kind: KindMQTT, label: "MQTT", port: 1883}, "hivemq4": {kind: KindMQTT, label: "MQTT", port: 1883},
	"vernemq": {kind: KindMQTT, label: "MQTT", port: 1883},
	"adminer": {kind: KindAdmin, label: "Adminer", http: 8080, sub: "admin"}, "phpmyadmin": {kind: KindAdmin, label: "phpMyAdmin", http: 80, sub: "admin"},
	"pgadmin4": {kind: KindAdmin, label: "pgAdmin", http: 80, sub: "admin"}, "mongo-express": {kind: KindAdmin, label: "mongo-express", http: 8081, sub: "admin"},
	"redis-commander": {kind: KindAdmin, label: "Redis Commander", http: 8081, sub: "admin"}, "redisinsight": {kind: KindAdmin, label: "RedisInsight", http: 5540, sub: "admin"},
	"grafana": {kind: KindAdmin, label: "Grafana", http: 3000, sub: "grafana"}, "kibana": {kind: KindAdmin, label: "Kibana", http: 5601, sub: "kibana"},
	"prometheus": {kind: KindAdmin, label: "Prometheus", http: 9090, sub: "prometheus"}, "portainer-ce": {kind: KindAdmin, label: "Portainer", http: 9000, sub: "portainer"},
	"cloudbeaver": {kind: KindAdmin, label: "CloudBeaver", http: 8978, sub: "admin"}, "dbgate": {kind: KindAdmin, label: "DbGate", http: 3000, sub: "admin"},
	"nginx": {kind: KindWeb, http: 80}, "nginx-unprivileged": {kind: KindWeb, http: 8080}, "caddy": {kind: KindWeb, http: 80},
	"httpd": {kind: KindWeb, http: 80}, "apache": {kind: KindWeb, http: 80}, "openresty": {kind: KindWeb, http: 80},
	"nextcloud": {kind: KindWeb, http: 80}, "wordpress": {kind: KindWeb, http: 80}, "ghost": {kind: KindWeb, http: 2368},
	"gitea": {kind: KindWeb, http: 3000}, "forgejo": {kind: KindWeb, http: 3000}, "jellyfin": {kind: KindWeb, http: 8096},
	"vaultwarden": {kind: KindWeb, http: 80}, "uptime-kuma": {kind: KindWeb, http: 3001}, "paperless-ngx": {kind: KindWeb, http: 8000},
	"immich-server": {kind: KindWeb, http: 2283}, "home-assistant": {kind: KindWeb, http: 8123}, "n8n": {kind: KindWeb, http: 5678},
	"mailpit": {kind: KindWeb, http: 8025}, "matomo": {kind: KindWeb, http: 80}, "drupal": {kind: KindWeb, http: 80},
	"joomla": {kind: KindWeb, http: 80}, "mediawiki": {kind: KindWeb, http: 80}, "bookstack": {kind: KindWeb, http: 80},
	"minio": {kind: KindWeb, http: 9001}, "keycloak": {kind: KindWeb, http: 8080}, "whoami": {kind: KindWeb, http: 80},
	"minecraft-server": {kind: KindGame, label: "Minecraft", port: 25565},
}

// httpPorts are container ports that usually speak HTTP; httpsPorts speak
// HTTPS (the gateway then talks HTTPS to the service).
var (
	httpPorts  = []int{80, 8080, 3000, 8000, 5000, 8081, 8008, 8888, 3001, 4000, 5173, 9000, 2368, 8096, 9090, 8123, 5678, 8025, 7860, 1337, 4200, 8082, 8090, 10000}
	httpsPorts = []int{443, 8443, 9443}
)

// nonHTTP are well-known ports of other protocols.
var nonHTTP = map[int]struct{ kind, label string }{
	1883: {KindMQTT, "MQTT"}, 8883: {KindMQTT, "MQTT über TLS"}, 25: {KindMail, "SMTP"}, 465: {KindMail, "SMTP über TLS"},
	587: {KindMail, "SMTP (Submission)"}, 143: {KindMail, "IMAP"}, 993: {KindMail, "IMAP über TLS"}, 110: {KindMail, "POP3"},
	995: {KindMail, "POP3 über TLS"}, 22: {KindOther, "SSH"}, 2222: {KindOther, "SSH"}, 21: {KindOther, "FTP"},
	5432: {KindDatabase, "PostgreSQL"}, 3306: {KindDatabase, "MySQL"}, 27017: {KindDatabase, "MongoDB"}, 6379: {KindCache, "Redis"},
	11211: {KindCache, "Memcached"}, 5672: {KindQueue, "AMQP"}, 4222: {KindQueue, "NATS"}, 9092: {KindQueue, "Kafka"},
	1433: {KindDatabase, "SQL Server"}, 9042: {KindDatabase, "Cassandra"}, 7687: {KindDatabase, "Bolt"},
	25565: {KindGame, "Minecraft"}, 27015: {KindGame, "Spieleserver"}, 7777: {KindGame, "Spieleserver"}, 2456: {KindGame, "Spieleserver"},
	5060: {KindOther, "SIP"}, 3478: {KindOther, "STUN/TURN"}, 53: {KindOther, "DNS"}, 1194: {KindOther, "OpenVPN"}, 51820: {KindOther, "WireGuard"},
}

var (
	mainNames   = []string{"web", "app", "frontend", "front", "www", "site", "nginx", "caddy", "proxy", "server", "ui", "portal", "shop", "website"}
	apiNames    = []string{"api", "backend", "graphql", "rest", "gateway"}
	workerNames = []string{"worker", "cron", "queue", "scheduler", "jobs", "job", "sidekiq", "celery", "beat", "consumer", "horizon", "runner"}
)

func nameHas(name string, list []string) bool {
	n := strings.ToLower(name)
	for _, w := range list {
		if n == w || strings.HasPrefix(n, w+"-") || strings.HasPrefix(n, w+"_") || strings.HasSuffix(n, "-"+w) || strings.HasSuffix(n, "_"+w) {
			return true
		}
	}
	return false
}

func reason(code, text string, kv ...string) Reason {
	r := Reason{Code: code, Text: text, Params: map[string]string{}}
	for i := 0; i+1 < len(kv); i += 2 {
		r.Params[kv[i]] = kv[i+1]
	}
	return r
}

// candidatePorts lists the container ports of a service with where they come
// from, without duplicates: Compose ports, expose, the image, known defaults.
func candidatePorts(s Service, k known, isKnown bool) (ports []int, source map[int]string) {
	source = map[int]string{}
	add := func(p int, src string) {
		if p > 0 && !slices.Contains(ports, p) {
			ports = append(ports, p)
			source[p] = src
		}
	}
	if v := s.Labels["con10er.http.port"]; v != "" {
		if p, err := strconv.Atoi(v); err == nil {
			add(p, "label")
		}
	}
	for _, p := range s.Ports {
		if p.Protocol == "" || p.Protocol == "tcp" {
			add(p.Target, "compose")
		}
	}
	for _, p := range s.Expose {
		add(p, "expose")
	}
	for _, p := range s.ImageExpose {
		add(p, "image")
	}
	if isKnown {
		add(k.http, "known")
		add(k.port, "known")
	}
	return ports, source
}

// webCandidate is a service that can answer HTTP.
type webCandidate struct {
	idx   int
	port  int
	https bool
	score int
	why   string
	src   string
}

func isHTTPPort(p int) bool { return slices.Contains(httpPorts, p) }

// IsWebPort reports whether a container port usually speaks HTTP or HTTPS.
func IsWebPort(p int) bool   { return isHTTPPort(p) || isHTTPSPort(p) }
func isHTTPSPort(p int) bool { return slices.Contains(httpsPorts, p) }

func publishes(s Service, target int) bool {
	for _, p := range s.Ports {
		if p.Target == target && !p.Local() {
			return true
		}
	}
	return false
}

// udpToo returns the port of a protocol that needs UDP and TCP on the host
// (TURN, DNS, SIP): a TCP route would take one half away. HTTP/3 is no such
// protocol, its ports are HTTP ports. 0 means none.
func udpToo(s Service) int {
	for _, p := range s.Ports {
		if _, ok := nonHTTP[p.Target]; !ok || p.Protocol != "udp" || p.Local() {
			continue
		}
		if slices.ContainsFunc(s.Ports, func(o Port) bool {
			return o.Target == p.Target && (o.Protocol == "" || o.Protocol == "tcp") && !o.Local()
		}) {
			return p.Target
		}
	}
	return 0
}

func publishedOn(s Service, hostPorts ...int) bool {
	for _, p := range s.Ports {
		if slices.Contains(hostPorts, p.Published) && !p.Local() {
			return true
		}
	}
	return false
}

// Propose decides for every service how it should be reachable.
func Propose(services []Service, opts Options) []Choice {
	out := make([]Choice, len(services))
	dependedOn := map[string]bool{}
	for _, s := range services {
		for _, d := range s.DependsOn {
			dependedOn[d] = true
		}
	}
	var web []webCandidate
	allowIP := allowFor(opts.ClientIP)
	for i, s := range services {
		name := imageName(s.Image)
		k, isKnown := knownImages[name]
		if !isKnown && strings.HasPrefix(name, "rabbitmq") {
			k, isKnown = knownImages["rabbitmq"], true
		}
		c := Choice{Service: s.Name, Image: s.Image, Kind: KindOther, Mode: ModeInternal}
		ports, src := candidatePorts(s, k, isKnown)
		for _, p := range ports {
			if isHTTPPort(p) || isHTTPSPort(p) || (isKnown && k.http == p) || src[p] == "label" {
				c.HTTPPorts = append(c.HTTPPorts, p)
			}
		}
		onlyUDP := len(s.Ports) > 0 && !slices.ContainsFunc(s.Ports, func(p Port) bool { return p.Protocol == "" || p.Protocol == "tcp" })
		switch {
		case s.NetworkMode == "host":
			c.Reason = reason("host_network", "Läuft im Netz des Hosts (network_mode: host), das Gateway kann ihn nicht im Projektnetz erreichen")
		case onlyUDP:
			c.UDP = true
			c.Reason = reason("udp", "Nur UDP-Ports: die bleiben veröffentlicht, GateControl leitet nur HTTP und TCP weiter")
		case !isKnown && udpToo(s) != 0:
			c.Port = udpToo(s)
			c.Reason = reason("udp_tcp", fmt.Sprintf("Port %d über UDP und TCP: Die Ports bleiben veröffentlicht, GateControl leitet kein UDP weiter", c.Port),
				"port", strconv.Itoa(c.Port))
		case nameHas(s.Name, workerNames) && len(s.Ports) == 0 && len(s.Expose) == 0:
			c.Kind = KindWorker
			c.Reason = reason("worker", "Kein Port im Compose, Hintergrundjobs")
		case isKnown && k.kind == KindQueue && name == "rabbitmq" && strings.Contains(imageTag(s.Image), "management"):
			c.Kind, c.Mode, c.Port, c.Label = KindAdmin, ModeSubdomain, 15672, "rabbitmq"
			c.HTTPPorts = []int{15672}
			c.RouteLogin, c.IPAllow = true, allowIP
			c.Reason = reason("admin_tool", "Verwaltungsoberfläche von RabbitMQ erkannt, darum geschützt (AMQP 5672 bleibt intern)", "tool", "RabbitMQ")
		case isKnown && (k.kind == KindDatabase || k.kind == KindCache || k.kind == KindQueue || k.kind == KindSearch):
			c.Kind = k.kind
			port := k.port
			if len(ports) > 0 && !slices.Contains(ports, port) {
				port = ports[0]
			}
			switch k.kind {
			case KindDatabase:
				c.Reason = reason("database", fmt.Sprintf("Datenbank, Port %d ist kein HTTP", port), "port", strconv.Itoa(port))
			case KindCache:
				c.Reason = reason("cache", "Cache, wird nur von den anderen Diensten genutzt", "users", users(s.Name, services))
				if u := users(s.Name, services); u != "" {
					c.Reason.Text = "Cache, wird nur von " + u + " genutzt"
				}
			case KindSearch:
				c.Reason = reason("search", "Suchindex, nur für die anderen Dienste")
			default:
				c.Reason = reason("queue", fmt.Sprintf("%s, nur für die anderen Dienste", k.label), "what", k.label)
			}
			c.Port = port
		case isKnown && k.kind == KindMQTT:
			// GateControl takes TLS on 8883 with a certificate and forwards
			// plain TCP to 1883; a broker that only speaks TLS on 8883 is
			// passed through.
			c.Kind, c.Mode, c.Label, c.TLS = KindMQTT, ModeTCP, "mqtt", true
			c.Port, c.EntryPort = 1883, 8883
			if !slices.Contains(ports, 1883) && slices.Contains(ports, 8883) {
				c.Port, c.TLS = 8883, false
			}
			if c.TLS {
				c.Reason = reason("mqtt_tls", "MQTT, kein HTTP. GateControl nimmt TLS auf 8883 an (Zertifikat) und leitet TCP an 1883 weiter")
			} else {
				c.Reason = reason("mqtt_passthrough", "MQTT über TLS (8883), kein HTTP. TCP-Route in GateControl, TLS spricht der Dienst")
			}
		case isKnown && k.kind == KindGame:
			c.Kind, c.Mode, c.Label, c.Port, c.EntryPort = KindGame, ModeTCP, s.Name, k.port, k.port
			c.Reason = reason("tcp_port", fmt.Sprintf("%s auf Port %d, kein HTTP. TCP-Route in GateControl", k.label, k.port),
				"what", k.label, "port", strconv.Itoa(k.port))
		case isKnown && k.kind == KindAdmin:
			c.Kind, c.Mode, c.Label = KindAdmin, ModeSubdomain, k.sub
			c.Port = k.http
			if len(c.HTTPPorts) > 0 && !slices.Contains(c.HTTPPorts, c.Port) {
				c.Port = c.HTTPPorts[0]
			}
			c.RouteLogin, c.IPAllow = true, allowIP
			c.Reason = reason("admin_tool", "Admin-Werkzeug erkannt, darum geschützt", "tool", k.label)
		default:
			// Web services and the unknown.
			var cand *webCandidate
			for _, p := range ports {
				ok := isHTTPPort(p) || isHTTPSPort(p) || (isKnown && k.http == p) || src[p] == "label"
				if !ok {
					continue
				}
				w := webCandidate{idx: i, port: p, https: isHTTPSPort(p), src: src[p]}
				if cand == nil || better(s, w, *cand) {
					cp := w
					cand = &cp
				}
			}
			if cand != nil {
				c.Kind = KindWeb
				if nameHas(s.Name, apiNames) {
					c.Kind = KindAPI
				}
				cand.score, cand.why = scoreWeb(s, *cand, dependedOn[s.Name], isKnown && k.kind == KindWeb)
				web = append(web, *cand)
				c.Port, c.BackendHTTPS = cand.port, cand.https
				break
			}
			// Not HTTP: a known protocol port becomes a TCP route, otherwise internal.
			for _, p := range ports {
				if np, ok := nonHTTP[p]; ok && (np.kind == KindMQTT || np.kind == KindMail || np.kind == KindGame || np.kind == KindOther) && publishes(s, p) {
					c.Kind, c.Mode, c.Port, c.EntryPort, c.Label = np.kind, ModeTCP, p, p, s.Name
					c.Reason = reason("tcp_port", fmt.Sprintf("%s auf Port %d, kein HTTP. TCP-Route in GateControl", np.label, p),
						"what", np.label, "port", strconv.Itoa(p))
					break
				}
				if np, ok := nonHTTP[p]; ok && c.Port == 0 {
					c.Kind, c.Port = np.kind, p
					c.Reason = reason("protocol_internal", fmt.Sprintf("%s auf Port %d, kein HTTP", np.label, p), "what", np.label, "port", strconv.Itoa(p))
				}
			}
			if c.Mode == ModeTCP || c.Reason.Code != "" {
				break
			}
			switch {
			case len(ports) == 0 && nameHas(s.Name, workerNames):
				c.Kind = KindWorker
				c.Reason = reason("worker", "Kein Port im Compose, Hintergrundjobs")
			case len(ports) == 0:
				c.Reason = reason("no_port", "Kein Port im Compose und keiner im Image bekannt")
			default:
				c.Port = ports[0]
				c.Reason = reason("unknown_port", fmt.Sprintf("Port %d ist kein bekannter HTTP-Port; bei Bedarf als Subdomain wählen", ports[0]),
					"port", strconv.Itoa(ports[0]))
			}
		}
		out[i] = c
	}
	// The main service: the best scored web candidate.
	sort.SliceStable(web, func(a, b int) bool {
		if web[a].score != web[b].score {
			return web[a].score > web[b].score
		}
		return services[web[a].idx].Name < services[web[b].idx].Name
	})
	labels := map[string]bool{}
	for _, c := range out {
		if c.Mode == ModeSubdomain || c.Mode == ModeTCP {
			labels[c.Label] = true
		}
	}
	for n, w := range web {
		s := services[w.idx]
		c := &out[w.idx]
		port := strconv.Itoa(w.port)
		if n == 0 {
			c.Mode = ModeMain
			proto, pub := "HTTP", ""
			if w.https {
				proto = "HTTP(S)"
			}
			for _, p := range s.Ports {
				if (p.Published == 443 || p.Published == 80) && !p.Local() {
					pub = strconv.Itoa(p.Published)
					break
				}
			}
			why := w.why
			if why == "http" && len(web) == 1 {
				why = "only"
			}
			c.Reason = reason("main_"+why, mainText(w.why, s, w, len(web)), "port", port, "proto", proto, "published", pub, "name", s.Name)
			continue
		}
		c.Mode, c.Label = ModeSubdomain, subLabel(s.Name, labels)
		labels[c.Label] = true
		if c.Kind == KindAPI {
			c.Alternative = ModePath
			c.Path = "/" + c.Label
			c.Reason = reason("api", fmt.Sprintf("HTTP auf %s%s, Name „%s“. Alternative: Pfad /%s", port, sourceText(w.src), s.Name, c.Label),
				"port", port, "source", w.src, "name", s.Name, "path", "/"+c.Label)
			continue
		}
		c.Reason = reason("http_sub", fmt.Sprintf("Weiterer Webdienst, HTTP auf %s%s", port, sourceText(w.src)), "port", port, "source", w.src)
	}
	// Admin tools share "admin": the first one keeps it, the others use their name.
	seen := map[string]bool{}
	for i := range out {
		c := &out[i]
		if c.Mode != ModeSubdomain && c.Mode != ModeTCP {
			continue
		}
		if seen[c.Label] {
			c.Label = subLabel(c.Service, seen)
		}
		seen[c.Label] = true
	}
	return out
}

func sourceText(src string) string {
	switch src {
	case "image":
		return " (EXPOSE im Image)"
	case "expose":
		return " (expose im Compose)"
	case "label":
		return " (Label con10er.http.port)"
	}
	return ""
}

// better prefers HTTP ports in the order of httpPorts, published ones first.
func better(s Service, a, b webCandidate) bool {
	if pa, pb := publishes(s, a.port), publishes(s, b.port); pa != pb {
		return pa
	}
	// What the Compose file says beats what the image declares.
	srcRank := map[string]int{"label": 0, "compose": 1, "expose": 2, "image": 3, "known": 4}
	if ra, rb := srcRank[a.src], srcRank[b.src]; ra != rb {
		return ra < rb
	}
	ia, ib := slices.Index(httpPorts, a.port), slices.Index(httpPorts, b.port)
	if ia < 0 {
		ia = 100 + slices.Index(httpsPorts, a.port)
	}
	if ib < 0 {
		ib = 100 + slices.Index(httpsPorts, b.port)
	}
	return ia < ib
}

// scoreWeb rates how likely a service is the main one; why names the
// strongest hint.
func scoreWeb(s Service, w webCandidate, dependedOn, webImage bool) (int, string) {
	score, why := 0, "http"
	if publishedOn(s, 80, 443) {
		score += 6
		why = "public_port"
	} else if publishes(s, w.port) {
		score += 2
		why = "published"
	}
	if nameHas(s.Name, mainNames) {
		score += 4
		if why == "http" {
			why = "name"
		}
	}
	if nameHas(s.Name, apiNames) {
		score -= 3
	}
	if !dependedOn && len(s.DependsOn) > 0 {
		score += 2
		if why == "http" {
			why = "root"
		}
	}
	if webImage {
		score++
	}
	if s.Labels["con10er.domain"] == "main" {
		score += 50
		why = "label"
	}
	return score, why
}

func mainText(why string, s Service, w webCandidate, n int) string {
	port := strconv.Itoa(w.port)
	proto := "HTTP"
	if w.https {
		proto = "HTTP(S)"
	}
	switch why {
	case "public_port":
		pub := ""
		for _, p := range s.Ports {
			if (p.Published == 443 || p.Published == 80) && !p.Local() {
				pub = strconv.Itoa(p.Published)
				break
			}
		}
		return fmt.Sprintf("Einziger Dienst mit Port %s im Compose, Container-Port %s spricht %s", pub, port, proto)
	case "label":
		return "Label con10er.domain=main gesetzt"
	case "name":
		return fmt.Sprintf("Name „%s“ und %s auf %s", s.Name, proto, port)
	case "root":
		return fmt.Sprintf("%s auf %s, nutzt die anderen Dienste (Anfang der depends_on-Kette)", proto, port)
	case "published":
		return fmt.Sprintf("%s auf %s, Port ist veröffentlicht", proto, port)
	}
	if n == 1 {
		return fmt.Sprintf("Einziger Webdienst, %s auf %s", proto, port)
	}
	return fmt.Sprintf("%s auf %s", proto, port)
}

// subLabel returns a free DNS label for a service.
func subLabel(name string, taken map[string]bool) string {
	base := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case r == '_' || r == '.':
			return '-'
		}
		return -1
	}, name)
	base = strings.Trim(base, "-")
	if base == "" {
		base = "app"
	}
	if len(base) > 50 {
		base = base[:50]
	}
	l := base
	for i := 2; taken[l]; i++ {
		l = base + "-" + strconv.Itoa(i)
	}
	return l
}

// users lists the services that depend on name ("api" or "api und worker").
func users(name string, services []Service) string {
	var u []string
	for _, s := range services {
		if slices.Contains(s.DependsOn, name) {
			u = append(u, s.Name)
		}
	}
	switch len(u) {
	case 0:
		return ""
	case 1:
		return u[0]
	}
	return strings.Join(u[:len(u)-1], ", ") + " und " + u[len(u)-1]
}

// allowFor suggests an IP allow list for the client address: the address
// itself (IPv4 /32, IPv6 /64) when it is public.
func allowFor(ip string) []string {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return nil
	}
	a = a.Unmap()
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
		return nil
	}
	if a.Is4() {
		return []string{netip.PrefixFrom(a, 32).String()}
	}
	p, _ := a.Prefix(64)
	return []string{p.String()}
}

// Hostname returns the hostname of a choice under domain ("" when the
// service is internal).
func Hostname(domain string, c Choice) string {
	switch c.Mode {
	case ModeMain, ModePath:
		return domain
	case ModeSubdomain, ModeTCP:
		if c.Label == "" {
			return domain
		}
		return c.Label + "." + domain
	}
	return ""
}

// Address returns how a choice is reached, for display: https://host,
// https://host/path or host:port.
func Address(domain string, c Choice) string {
	h := Hostname(domain, c)
	switch c.Mode {
	case ModeMain, ModeSubdomain:
		return "https://" + h
	case ModePath:
		return "https://" + h + c.Path
	case ModeTCP:
		return h + ":" + strconv.Itoa(c.EntryPort)
	}
	return ""
}

// ValidLabel reports whether l is a usable DNS label.
func ValidLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for _, r := range l {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// ValidPath reports whether p is a usable path prefix ("/api").
func ValidPath(p string) bool {
	if len(p) < 2 || p[0] != '/' || len(p) > 100 || strings.HasSuffix(p, "/") || strings.Contains(p, "//") {
		return false
	}
	for _, r := range p[1:] {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-_./~", r) {
			return false
		}
	}
	return true
}

// Check validates the choices against each other: hostnames, paths and
// entry ports must be unique, exactly one service may use the main domain
// without a path.
func Check(domain string, choices []Choice) error {
	hosts := map[string]string{}
	paths := map[string]string{}
	entries := map[int]string{}
	mains := 0
	for _, c := range choices {
		if len(c.Aliases) > 0 && c.Mode != ModeSubdomain && c.Mode != ModeMain {
			return fmt.Errorf("%s: Zusatznamen gibt es nur für die Hauptdomain und Subdomains", c.Service)
		}
		switch c.Mode {
		case ModeInternal:
			continue
		case ModeMain:
			mains++
		case ModeSubdomain, ModeTCP:
			if !ValidLabel(c.Label) {
				return fmt.Errorf("%s: ungültige Subdomain %q (Kleinbuchstaben, Ziffern und -)", c.Service, c.Label)
			}
		case ModePath:
			if !ValidPath(c.Path) {
				return fmt.Errorf("%s: ungültiger Pfad %q (z. B. /api)", c.Service, c.Path)
			}
			if o, ok := paths[c.Path]; ok {
				return fmt.Errorf("%s und %s nutzen denselben Pfad %s", o, c.Service, c.Path)
			}
			paths[c.Path] = c.Service
		default:
			return fmt.Errorf("%s: unbekannte Art %q", c.Service, c.Mode)
		}
		if c.Port < 1 || c.Port > 65535 {
			return fmt.Errorf("%s: Port fehlt", c.Service)
		}
		if c.Mode == ModeTCP {
			if c.EntryPort < 1 || c.EntryPort > 65535 {
				return fmt.Errorf("%s: Eingangsport fehlt", c.Service)
			}
			if o, ok := entries[c.EntryPort]; ok {
				return fmt.Errorf("%s und %s nutzen denselben Eingangsport %d", o, c.Service, c.EntryPort)
			}
			if slices.Contains([]int{22, 80, 443, 51820}, c.EntryPort) {
				return fmt.Errorf("%s: Eingangsport %d gehört GateControl", c.Service, c.EntryPort)
			}
			entries[c.EntryPort] = c.Service
			continue
		}
		if c.Mode == ModeSubdomain || c.Mode == ModeMain {
			h := Hostname(domain, c)
			if o, ok := hosts[h]; ok {
				return fmt.Errorf("%s und %s nutzen beide %s", o, c.Service, h)
			}
			hosts[h] = c.Service
		}
	}
	// Aliases are checked after all hostnames are known.
	for _, c := range choices {
		if c.Mode != ModeSubdomain && c.Mode != ModeMain {
			continue
		}
		for _, a := range c.Aliases {
			if !validHost(a) {
				return fmt.Errorf("%s: ungültiger Zusatzname %q (z. B. www.%s)", c.Service, a, domain)
			}
			if o, ok := hosts[a]; ok {
				return fmt.Errorf("%s und %s nutzen beide %s", o, c.Service, a)
			}
			hosts[a] = c.Service
		}
	}
	if mains > 1 {
		return fmt.Errorf("nur ein Dienst kann die Hauptdomain bekommen")
	}
	return nil
}

// validHost reports whether h is a lower-case DNS name with two or more labels.
func validHost(h string) bool {
	if len(h) > 253 || !strings.Contains(h, ".") {
		return false
	}
	for _, l := range strings.Split(h, ".") {
		if !ValidLabel(l) {
			return false
		}
	}
	return true
}
