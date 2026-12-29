package cloudproxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// createBody is an ordinary definition of customer B, changed by f.
func createBody(f func(obj)) string {
	m := obj{
		"Image": "alpine:3.22", "Cmd": []string{"sh"}, "Labels": obj{projectLabel: prefixB + "web"},
		"HostConfig":       obj{"NetworkMode": prefixB + "web_default"},
		"NetworkingConfig": obj{"EndpointsConfig": obj{prefixB + "web_default": obj{"Aliases": []string{"web"}}}},
	}
	if f != nil {
		f(m)
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

// withHost sets one HostConfig field, given as JSON.
func withHost(key, value string) string {
	return createBody(func(m obj) { m["HostConfig"].(obj)[key] = json.RawMessage(value) })
}

func with(key, value string) string {
	return createBody(func(m obj) { m[key] = json.RawMessage(value) })
}

const createURL = "/v1.51/containers/create?name=" + prefixB + "web-x-1"

func TestCreateRefused(t *testing.T) {
	bodies := []string{
		"", "null", "[]", "{}", `{"Image":"alpine:3.22"}`, createBody(nil) + `{"HostConfig":{"Privileged":true}}`,
		withHost("Privileged", "true"), withHost("privileged", "true"), withHost("PRIVILEGED", "true"),
		strings.Replace(createBody(nil), `"HostConfig":{`, `"HostConfig":{"Privileged":false,"privileged":true,`, 1),
		strings.Replace(createBody(nil), `"HostConfig":{`, `"hostconfig":{"Privileged":true},"HostConfig":{`, 1),

		withHost("NetworkMode", `"host"`), withHost("NetworkMode", `""`), withHost("NetworkMode", `"bridge"`), withHost("NetworkMode", `"default"`),
		withHost("PidMode", `"host"`), withHost("IpcMode", `"host"`), withHost("UTSMode", `"host"`), withHost("UsernsMode", `"host"`),
		withHost("CgroupnsMode", `"host"`), withHost("Cgroup", `"container:x"`), withHost("Isolation", `"hyperv"`),

		withHost("Binds", `["/:/host"]`), withHost("Binds", `["/var/run/docker.sock:/s"]`), withHost("Binds", `["`+prefixA+`data:/d"]`),
		withHost("Binds", `["`+anonA+`:/d"]`), withHost("Binds", `["`+hexID("0")+`:/d"]`), withHost("Binds", `["shop_data:/d"]`), withHost("Binds", `["/d"]`),
		withHost("Binds", `["../x:/d"]`), withHost("Binds", `["`+prefixB+`/../x:/d"]`), withHost("Binds", `["`+prefixB+`:/d"]`), withHost("Binds", `[":/d"]`),
		withHost("Binds", `["`+prefixB+`data:/d:shared"]`), withHost("Binds", `["`+prefixB+`data:/d:ro:/x"]`),
		withHost("Binds", `["`+prefixB+`data:/proc"]`), withHost("Binds", `["`+prefixB+`data:/x/../sys/fs"]`), withHost("Binds", `["`+prefixB+`data:/dev/console"]`),
		withHost("Mounts", `[{"Type":"bind","Source":"/","Target":"/h"}]`), withHost("Mounts", `[{"Source":"/","Target":"/h"}]`),
		withHost("Mounts", `[{"Type":"BIND","Source":"/","Target":"/h"}]`), withHost("Mounts", `[{"Type":"npipe","Source":"x","Target":"/h"}]`),
		withHost("Mounts", `[{"Type":"cluster","Source":"x","Target":"/h"}]`), withHost("Mounts", `[{"Type":"image","Source":"`+refPrivate+`","Target":"/h"}]`),
		withHost("Mounts", `[{"Type":"volume","Source":"`+prefixA+`data","Target":"/h"}]`), withHost("Mounts", `[{"Type":"volume","Source":"/etc","Target":"/h"}]`),
		withHost("Mounts", `[{"type":"volume","source":"`+prefixB+`data","Target":"/h","SOURCE":"`+prefixA+`data"}]`),
		withHost("Mounts", `[{"Type":"volume","Source":"`+prefixB+`new","Target":"/h","VolumeOptions":{"DriverConfig":{"Name":"local","Options":{"type":"none","o":"bind","device":"/"}}}}]`),
		withHost("Mounts", `[{"Type":"volume","Target":"/h","VolumeOptions":{"DriverConfig":{"Options":{"type":"nfs"}}}}]`),
		withHost("Mounts", `[{"Type":"volume","Source":"`+prefixB+`new","Target":"/h","VolumeOptions":{"DriverConfig":{"Name":"nfs"}}}]`),
		withHost("Mounts", `[{"Type":"volume","Source":"`+prefixB+`data","Target":"/h","VolumeOptions":{"Subpath":"../x"}}]`),
		withHost("Mounts", `[{"Type":"volume","Source":"`+prefixB+`data","Target":"/h","VolumeOptions":{"Labels":{"io.con10er.role":"x"}}}]`),
		withHost("Mounts", `[{"Type":"volume","Source":"`+prefixB+`data","Target":"/h","BindOptions":{"Propagation":"rshared"}}]`),
		withHost("Mounts", `[{"Type":"tmpfs","Source":"/etc","Target":"/h"}]`), withHost("Mounts", `[{"Type":"tmpfs","Target":"/h","TmpfsOptions":{"Options":[["dev"]]}}]`),
		withHost("Tmpfs", `{"/x":"dev,suid"}`), withHost("Tmpfs", `{"/proc":""}`), withHost("Tmpfs", `{"/x":"size=1m,mpol=bind:0"}`),
		withHost("VolumeDriver", `"nfs"`), withHost("StorageOpt", `{"size":"1t"}`), withHost("ContainerIDFile", `"/etc/x"`),

		withHost("Devices", `[{"PathOnHost":"/dev/sda","PathInContainer":"/dev/sda","CgroupPermissions":"rwm"}]`),
		withHost("DeviceCgroupRules", `["a *:* rwm"]`), withHost("DeviceRequests", `[{"Driver":"nvidia","Count":-1}]`),
		withHost("BlkioWeight", "1000"), withHost("BlkioDeviceReadBps", `[{"Path":"/dev/sda","Rate":1}]`), withHost("CpusetCpus", `"0"`),
		withHost("CpuRealtimeRuntime", "1"), withHost("CpuQuota", "1000000"), withHost("CpuShares", "262144"),
		withHost("OomKillDisable", "true"), withHost("OomScoreAdj", "-1000"), withHost("CgroupParent", `"/"`),
		withHost("Ulimits", `[{"Name":"rtprio","Soft":99,"Hard":99}]`), withHost("Ulimits", `[{"Name":"nofile","Soft":1,"Hard":-1}]`), withHost("Ulimits", `[null]`),

		withHost("CapAdd", `["SYS_ADMIN"]`), withHost("CapAdd", `["ALL"]`), withHost("CapAdd", `["cap_sys_module"]`), withHost("CapAdd", `["NET_ADMIN"]`),
		withHost("CapAdd", `["NET_RAW"]`), withHost("CapAdd", `["SYS_PTRACE"]`), withHost("CapAdd", `["DAC_READ_SEARCH"]`), withHost("CapAdd", `["CHOWN "]`),
		withHost("SecurityOpt", `["seccomp=unconfined"]`), withHost("SecurityOpt", `["apparmor=unconfined"]`), withHost("SecurityOpt", `["label=disable"]`),
		withHost("SecurityOpt", `["no-new-privileges:false"]`), withHost("SecurityOpt", `["systempaths=unconfined"]`),
		withHost("MaskedPaths", `[]`), withHost("ReadonlyPaths", `[]`), withHost("Sysctls", `{"kernel.shm_rmid_forced":"1"}`),
		withHost("Runtime", `"runc"`), withHost("Annotations", `{"dev.gvisor.flag.network":"host"}`),

		withHost("PortBindings", `{"80/tcp":[{"HostPort":"80"}]}`), withHost("PortBindings", `{"80/tcp":[{}]}`), withHost("PortBindings", `{"80/tcp":[]}`),
		withHost("PublishAllPorts", "true"),
		withHost("ExtraHosts", `["host.docker.internal:host-gateway"]`), withHost("ExtraHosts", `["x=HOST-GATEWAY"]`), withHost("ExtraHosts", `["x"]`),
		withHost("ExtraHosts", `["a\nb:192.0.2.1"]`), withHost("Dns", `["127.0.0.1"]`), withHost("Dns", `["169.254.169.254"]`), withHost("DnsSearch", `["a\nnameserver 1.1.1.1"]`),
		withHost("Links", `["`+prefixA+`web-web-1:db"]`), withHost("Links", `["`+ctA+`:db"]`),
		withHost("LogConfig", `{"Type":"syslog","Config":{"syslog-address":"tcp://10.0.0.1"}}`), withHost("LogConfig", `{"Type":"gelf"}`), withHost("LogConfig", `{"Type":"fluentd"}`),
		withHost("VolumesFrom", `["`+ctB+`:z"]`), withHost("NewField", "1"), withHost("KernelMemory", "1"),

		with("Labels", `{}`), with("Labels", `{"com.docker.compose.project":"`+prefixA+`web"}`), with("Labels", `{"com.docker.compose.project":"shop"}`),
		with("Labels", `{"com.docker.compose.project":"`+prefixB+`"}`), with("Labels", `{"COM.docker.compose.project":"`+prefixB+`web"}`),
		with("Labels", `{"com.docker.compose.project":"`+prefixB+`web","io.con10er.role":"server"}`),
		with("Labels", `{"com.docker.compose.project":"`+prefixB+`web","Io.Con10er.role":"server"}`),
		with("Labels", `{"com.docker.compose.project":"`+prefixB+`web","`+OwnerLabel+`":"`+prefixA+`"}`),
		with("Labels", `{"com.docker.compose.project":"`+prefixB+`web","com.docker.stack.namespace":"x"}`),
		with("Volumes", `{"/:/host":{}}`), with("Volumes", `{"x":{}}`), with("OnBuild", `["RUN x"]`), with("MacAddress", `"02:42:ac:11:00:02"`), with("Unknown", "1"),
		with("Image", `"`+refLabels+`"`), with("Image", `""`), with("Image", `"UPPER"`),
		with("NetworkingConfig", `{"EndpointsConfig":{"`+prefixB+`web_default":{"IPAMConfig":{"IPv4Address":"10.0.0.2"}}}}`),
		with("NetworkingConfig", `{"EndpointsConfig":{"`+prefixB+`web_default":{"DriverOpts":{"com.docker.network.endpoint.ifname":"x"}}}}`),
		with("NetworkingConfig", `{"EndpointsConfig":{"`+prefixB+`web_default":{"MacAddress":"02:42:ac:11:00:02"}}}`),
	}
	b := newBench(t)
	for _, body := range bodies {
		if status, msg := b.call("POST", createURL, body); status != http.StatusForbidden || !strings.Contains(msg, "CON10ER Cloud: ") {
			t.Errorf("%s: %d %s", body, status, msg)
		}
	}
	// Foreign objects look missing.
	for _, body := range []string{
		withHost("NetworkMode", `"`+prefixA+`web_default"`), withHost("NetworkMode", `"`+nwA+`"`), withHost("NetworkMode", `"shop_default"`),
		withHost("NetworkMode", `"container:`+ctA+`"`), withHost("NetworkMode", `"container:`+prefixA+`web-web-1"`), withHost("NetworkMode", `"container:"`),
		withHost("PidMode", `"container:`+ctHost+`"`), withHost("IpcMode", `"container:`+ctA+`"`), withHost("NetworkMode", `"container:`+ctAgent+`"`),
		withHost("VolumesFrom", `["`+ctA+`"]`), withHost("VolumesFrom", `["shop-db-1:ro"]`), withHost("VolumesFrom", `["`+ctHelperB+`"]`),
		with("NetworkingConfig", `{"EndpointsConfig":{"`+prefixA+`web_default":{}}}`), with("NetworkingConfig", `{"EndpointsConfig":{"bridge":{}}}`),
		with("Image", `"`+refPrivate+`"`), with("Image", `"`+imgPrivateA+`"`), with("Image", `"`+imgPrivateA[7:20]+`"`), with("Image", `"ghcr.io/a/private@sha256:`+hexID("8")+`"`),
	} {
		if status, msg := b.call("POST", createURL, body); status != http.StatusNotFound {
			t.Errorf("%s: %d %s", body, status, msg)
		}
	}
	for _, q := range []string{"", "?name=", "?name=shop", "?name=" + prefixA + "x", "?name=" + prefixB, "?name=" + prefixB + "a/b", "?name=x&name=" + prefixB + "x",
		"?name=" + ctA[:12] + "_" + prefixA + "x", "?name=" + prefixB + "x&platform=windows"} {
		if status, _ := b.call("POST", "/containers/create"+q, createBody(nil)); status != http.StatusForbidden {
			t.Errorf("%s: %d", q, status)
		}
	}
	if ch := b.docker.changes(); len(ch) != 0 {
		t.Errorf("reached Docker: %+v", ch)
	}
}

func TestCreateForwarded(t *testing.T) {
	b := newBench(t)
	b.pol.MemoryBytes, b.pol.NanoCPUs, b.pol.Pids, b.pol.Runtime = 1<<30, 1e9, 100, "runsc"
	body := createBody(func(m obj) {
		m["Labels"].(obj)["com.docker.compose.project.config_files"] = "/server/secret"
		m["Labels"].(obj)["com.docker.compose.project.working_dir"] = "/server/secret"
		m["Healthcheck"] = obj{"Test": []string{"CMD", "true"}, "Interval": 1000000}
		h := m["HostConfig"].(obj)
		h["Memory"], h["MemorySwap"], h["NanoCpus"], h["PidsLimit"] = 8<<30, -1, 0, -1
		h["Binds"] = []string{prefixB + "data:/d:ro", anonB + ":/anon"}
		h["VolumesFrom"] = []string{prefixB + "web-web-1:ro"}
		h["PidMode"] = "container:" + prefixB + "web-web-1"
		h["LogConfig"] = obj{"Type": "json-file", "Config": obj{"max-size": "100g"}}
		h["CapDrop"] = []string{"CHOWN"}
		h["OomKillDisable"] = false
		h["PortBindings"] = obj{}
	})
	// The last of several spellings counts, for the check and for Docker.
	body = strings.Replace(body, `"HostConfig":{`, `"HostConfig":{"memory":1,`, 1)
	if status, msg := b.call("POST", createURL, body); status != http.StatusCreated {
		t.Fatalf("%d %s", status, msg)
	}
	ch := b.docker.changes()
	if len(ch) != 1 || ch[0].query != "name="+prefixB+"web-x-1" {
		t.Fatalf("%+v", ch)
	}
	var out struct {
		Image       string
		Labels      map[string]string
		Healthcheck struct{ Interval int64 }
		HostConfig  obj
	}
	if err := json.Unmarshal([]byte(ch[0].body), &out); err != nil {
		t.Fatal(err)
	}
	h := out.HostConfig
	for k, want := range map[string]string{
		"Memory": "1.073741824e+09", "MemorySwap": "1.073741824e+09", "NanoCpus": "1e+09", "PidsLimit": "100", "Runtime": "runsc",
		"Binds": "[" + prefixB + "data:/d:ro " + anonB + ":/anon]", "VolumesFrom": "[" + ctB + ":ro]", "PidMode": "container:" + ctB,
		"CapDrop": "[CHOWN MKNOD NET_RAW]", "MaskedPaths": "<nil>", "ReadonlyPaths": "<nil>", "Privileged": "false", "CgroupnsMode": "private",
		"LogConfig": "map[Config:map[max-file:3 max-size:10m] Type:json-file]",
	} {
		if got := fmt.Sprint(h[k]); got != want {
			t.Errorf("%s = %s, want %s", k, got, want)
		}
	}
	if out.Healthcheck.Interval != 1e9 || len(out.Labels) != 1 || strings.Contains(ch[0].body, "memory") {
		t.Errorf("%s", ch[0].body)
	}
	// An ID is passed on in full.
	b.call("POST", createURL, with("Image", `"`+imgPublic[7:20]+`"`))
	if ch := b.docker.changes(); len(ch) != 2 || !strings.Contains(ch[1].body, `"Image":"`+imgPublic+`"`) {
		t.Errorf("%+v", ch)
	}
}

// A customer cannot have containers that take forever to stop.
func TestStopTimes(t *testing.T) {
	b := newBench(t)
	for in, want := range map[string]string{"-1": "120", "2147483647": "120", "121": "120", "0": "0", "45": "45", "null": "<nil>"} {
		if status, msg := b.call("POST", createURL, with("StopTimeout", in)); status != http.StatusCreated {
			t.Fatalf("%s: %d %s", in, status, msg)
		}
		ch := b.docker.changes()
		var out obj
		_ = json.Unmarshal([]byte(ch[len(ch)-1].body), &out)
		if got := fmt.Sprint(out["StopTimeout"]); got != want {
			t.Errorf("StopTimeout %s becomes %s, want %s", in, got, want)
		}
	}
	for sig, want := range map[string]int{"SIGCONT": 403, "18": 403, "SIGSTOP": 403, "SIGCHLD": 403, "x": 403, "SIGTERM": 201, "int": 201, "QUIT": 201, "9": 201, "SIGRTMIN+3": 201, "": 201} {
		if status, _ := b.call("POST", createURL, with("StopSignal", `"`+sig+`"`)); status != want {
			t.Errorf("StopSignal %q: %d, want %d", sig, status, want)
		}
	}
	// The same for a single stop, and for containers from before.
	stop := func(query, want string) {
		t.Helper()
		if status, msg := b.call("POST", "/containers/"+ctB+"/"+query, ""); status >= 400 {
			t.Fatalf("%s: %d %s", query, status, msg)
		}
		ch := b.docker.changes()
		if got := ch[len(ch)-1].query; got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	stop("stop", "")
	stop("stop?t=-1", "t=120")
	stop("restart?t=99999", "t=120")
	stop("stop?t=7", "t=7")
	long := -1
	b.docker.find(ctB).stopTime = &long
	stop("stop", "t=120")
	stop("restart", "t=120")
	stop("stop?t=7", "t=7")
	for _, q := range []string{"stop?t=x", "stop?signal=SIGCONT", "restart?signal=18"} {
		if status, _ := b.call("POST", "/containers/"+ctB+"/"+q, ""); status != http.StatusForbidden {
			t.Errorf("%s: %d", q, status)
		}
	}
}

func TestSystem(t *testing.T) {
	helper := func(host string) string {
		return `{"Image":"restic/restic","Labels":{"io.con10er.helper":"backup"},"HostConfig":{"LogConfig":{"Type":"none"},"CapDrop":["ALL"],"CapAdd":["DAC_READ_SEARCH"]` + host + `}}`
	}
	b := newBench(t)
	b.pol.System, b.pol.Runtime, b.pol.MemoryBytes = true, "runsc", 1<<20
	mountB := `,"Mounts":[{"Type":"volume","Source":"` + prefixB + `data","Target":"/v","ReadOnly":true}]`
	for _, host := range []string{
		`,"Mounts":[{"Type":"volume","Source":"` + prefixA + `data","Target":"/v"}]`, `,"Mounts":[{"Type":"volume","Source":"con10er-restic-cache","Target":"/v"}]`,
		`,"Binds":["/:/h"]`, `,"Privileged":true`, `,"NetworkMode":"host"`, `,"PidMode":"host"`, `,"Devices":[{"PathOnHost":"/dev/sda"}]`, `,"SecurityOpt":["seccomp=unconfined"]`,
	} {
		if status, msg := b.call("POST", "/containers/create", helper(host)); status != http.StatusForbidden {
			t.Errorf("%s: %d %s", host, status, msg)
		}
	}
	if status, _ := b.call("POST", "/containers/create", helper(`,"NetworkMode":"`+prefixA+`web_default"`)); status != http.StatusNotFound {
		t.Errorf("foreign network: %d", status)
	}
	if len(b.docker.changes()) != 0 {
		t.Fatalf("%+v", b.docker.changes())
	}
	// Containers of others stay invisible, the agent may join a network.
	for ref, want := range map[string]int{ctA: 404, ctHost: 404, ctB: 200, ctHelperB: 200, ctAgent: 200} {
		if status, _ := b.call("GET", "/containers/"+ref+"/json", ""); status != want {
			t.Errorf("inspect %s: %d", ref[:4], status)
		}
	}
	for target, want := range map[string]int{nwB: 200, nwA: 404, nwHost: 404} {
		if status, _ := b.call("POST", "/networks/"+target+"/connect", `{"Container":"`+ctAgent+`"}`); status != want {
			t.Errorf("connect the agent to %s: %d", target[:4], status)
		}
	}
	if status, _ := b.call("POST", "/containers/"+ctAgent+"/stop", ""); status != http.StatusNotFound {
		t.Errorf("stop the agent: %d", status)
	}
	b.images.refs = nil // helpers use any image
	body := strings.Replace(helper(mountB), "restic/restic", "alpine:3.22", 1)
	if status, msg := b.call("POST", "/containers/create", body); status != http.StatusCreated {
		t.Fatalf("%d %s", status, msg)
	}
	ch := b.docker.changes()
	last := ch[len(ch)-1]
	if !strings.HasPrefix(last.query, "name="+prefixB+"con10er-") || !strings.Contains(last.body, `"`+OwnerLabel+`":"`+prefixB+`"`) || !strings.Contains(last.body, `"Runtime":"runsc"`) || !strings.Contains(last.body, `"Memory":1048576`) {
		t.Errorf("%+v", last)
	}
}

func FuzzMatch(f *testing.F) {
	for _, s := range []string{"/info", "/v1.51/containers/json", "/containers/abc/json", "/containers/..%2fx/json", "/images/a/b/c:1/json", "//info", "/exec/x/start"} {
		f.Add("GET", s)
		f.Add("POST", s)
	}
	f.Fuzz(func(t *testing.T, method, path string) {
		rt, h := match(method, path)
		if h == nil {
			return
		}
		if strings.ContainsAny(path, "%\\?#;{} \r\n\x00") || strings.Contains(path, "//") || strings.Contains(path, "/.") || strings.HasSuffix(path, "/") {
			t.Errorf("accepted %q", path)
		}
		if rt.ref != "" && !strings.HasPrefix(strings.TrimPrefix(path, rt.version), "/images/") && !strings.HasPrefix(strings.TrimPrefix(path, rt.version), "/distribution/") && !refRE.MatchString(rt.ref) {
			t.Errorf("%q has the ref %q", path, rt.ref)
		}
	})
}

// FuzzCreate checks what reaches Docker with a reader of its own that ignores
// the case of keys, like Docker does.
func FuzzCreate(f *testing.F) {
	f.Add(createBody(nil))
	f.Add(withHost("Binds", `["`+prefixB+`data:/d:ro"]`))
	f.Add(withHost("Mounts", `[{"Type":"volume","Source":"`+prefixB+`data","Target":"/h","VolumeOptions":{"NoCopy":true}}]`))
	f.Add(withHost("Tmpfs", `{"/x":"size=1m"}`))
	f.Add(withHost("CapAdd", `["chown"]`))
	f.Add(withHost("NetworkMode", `"container:`+ctB+`"`))
	f.Add(withHost("privileged", "true"))
	f.Add(withHost("MaskedPaths", "[]"))
	b := newBench(f)
	b.pol.MemoryBytes = 1 << 20
	f.Fuzz(func(t *testing.T, body string) {
		b.t = t
		before := len(b.docker.changes())
		status, _ := b.call("POST", createURL, body)
		ch := b.docker.changes()[before:]
		if status != http.StatusCreated {
			if len(ch) != 0 {
				t.Fatalf("%d, but reached Docker: %+v", status, ch)
			}
			return
		}
		var in map[string]any
		if err := json.Unmarshal([]byte(ch[0].body), &in); err != nil {
			t.Fatal(err)
		}
		labels := fmt.Sprint(in["Labels"])
		if !strings.Contains(labels, projectLabel+":"+prefixB) || strings.Contains(strings.ToLower(labels), "io.con10er") {
			t.Errorf("labels %s", labels)
		}
		host := in["HostConfig"].(map[string]any)
		for k, v := range host {
			bad := false
			switch strings.ToLower(k) {
			case "privileged", "publishallports", "oomkilldisable":
				bad = v == true
			case "pidmode", "ipcmode", "networkmode", "utsmode", "usernsmode", "cgroupnsmode":
				s := v.(string)
				bad = s == "host" || k == "NetworkMode" && (s == "" || s == "bridge" || s == "default") || strings.HasPrefix(s, "container:") && s != "container:"+ctB
			case "maskedpaths", "readonlypaths", "devices", "devicerequests", "devicecgrouprules", "sysctls", "annotations", "storageopt", "portbindings", "links":
				bad = v != nil
			case "memory", "memoryswap":
				bad = v.(float64) <= 0 || v.(float64) > 1<<20
			case "binds":
				list, _ := v.([]any)
				for _, x := range list {
					bad = bad || !strings.HasPrefix(x.(string), prefixB) && !strings.HasPrefix(x.(string), anonB+":")
				}
			case "mounts":
				list, _ := v.([]any)
				for _, x := range list {
					m := x.(map[string]any)
					src, _ := m["Source"].(string)
					bad = bad || m["Type"] != "volume" && m["Type"] != "tmpfs" || src != "" && src != anonB && !strings.HasPrefix(src, prefixB) ||
						strings.Contains(ch[0].body, "DriverConfig")
				}
			case "cgroupparent", "runtime", "volumedriver", "cgroup", "containeridfile":
				bad = v != ""
			}
			if bad {
				t.Errorf("%s = %v reached Docker", k, v)
			}
		}
	})
}
