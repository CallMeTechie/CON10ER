package cloudproxy

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
)

// maxNetworks limits the networks per Compose project: Docker has a fixed
// supply of address ranges for the whole host.
const maxNetworks = 10

// network looks up a network of the customer.
func (c *call) network(ref string) (network.Inspect, error) {
	var nw network.Inspect
	if !refRE.MatchString(ref) {
		return nw, notFound("network", ref)
	}
	err := c.get("/networks/"+ref, nil, &nw)
	if errors.Is(err, errMissing) || err == nil && (!c.ownName(nw.Name) || !idRE.MatchString(nw.ID) || c.pol.Hidden.project(nw.Labels)) {
		return network.Inspect{}, notFound("network", ref)
	}
	if err == nil {
		err = c.thaw(nw.Labels, "")
	}
	return nw, err
}

func (c *call) networkInspect() error {
	nw, err := c.network(c.route.ref)
	if err != nil {
		return err
	}
	// The agent of the host may be in the network too.
	for id, ep := range nw.Containers {
		if !c.ownContainerName(ep.Name) && !c.pol.System {
			delete(nw.Containers, id)
		}
	}
	nw.Status = nil
	return c.ok(nw)
}

func (c *call) networkList() error {
	f, err := c.filters("id", "name", "label", "driver", "dangling", "scope", "type")
	if err != nil {
		return err
	}
	list, err := c.networks(f)
	if errors.Is(err, errMissing) {
		return forbidden("ungültiger Filter")
	}
	if err != nil {
		return err
	}
	return c.ok(list)
}

func (c *call) networks(f map[string][]string) ([]network.Summary, error) {
	var all []network.Summary
	if err := c.get("/networks", filterQuery(f), &all); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(n network.Summary) bool { return !c.ownName(n.Name) || c.pol.Hidden.project(n.Labels) }), nil
}

func (c *call) networkCreate() error {
	var in network.CreateRequest
	if err := c.decode(&in); err != nil {
		return err
	}
	if !c.ownName(in.Name) {
		return forbidden("dieser Netzwerkname ist nicht erlaubt")
	}
	if in.Driver != "" && in.Driver != "bridge" {
		return forbidden("Netzwerktreiber %q ist nicht erlaubt", in.Driver)
	}
	if in.Scope != "" && in.Scope != "local" {
		return forbidden("Netzwerke für mehrere Hosts sind nicht erlaubt")
	}
	if len(in.Options) > 0 {
		return forbidden("Netzwerkoptionen (driver_opts) sind nicht erlaubt")
	}
	if in.EnableIPv6 != nil && *in.EnableIPv6 {
		return forbidden("IPv6-Netzwerke sind nicht erlaubt")
	}
	if ip := in.IPAM; ip != nil && (ip.Driver != "" && ip.Driver != "default" || len(ip.Options) > 0 || !isEmpty(ip.Config)) {
		return forbidden("eigene IP-Bereiche (ipam) sind nicht erlaubt, CON10ER vergibt sie")
	}
	if in.Ingress || in.ConfigOnly || in.ConfigFrom != nil && in.ConfigFrom.Network != "" {
		return forbidden("diese Netzwerkart ist nicht erlaubt")
	}
	if err := c.labels(in.Labels); err != nil {
		return err
	}
	if err := c.thaw(in.Labels, ""); err != nil {
		return err
	}
	if !c.pol.System && !c.ownProject(in.Labels) {
		return forbidden("Netzwerke gibt es nur in einem Stack")
	}
	c.createMu.Lock()
	defer c.createMu.Unlock()
	if !c.pol.System {
		list, err := c.networks(map[string][]string{"label": {projectLabel + "=" + in.Labels[projectLabel]}})
		if err != nil {
			return err
		}
		if len(list) >= maxNetworks {
			return forbidden("ein Stack darf höchstens %d Netzwerke haben", maxNetworks)
		}
	}
	return c.forwardJSON(http.MethodPost, "/networks/create", nil, network.CreateRequest{
		Name: in.Name, Driver: "bridge", Internal: in.Internal, Attachable: in.Attachable, Labels: in.Labels,
	})
}

func (c *call) networkRemove() error {
	nw, err := c.network(c.route.ref)
	if err != nil {
		return err
	}
	return c.forward(http.MethodDelete, "/networks/"+nw.ID, nil)
}

func (c *call) networkConnect() error {
	nw, err := c.network(c.route.ref)
	if err != nil {
		return err
	}
	var in network.ConnectRequest
	if err := c.decode(&in); err != nil {
		return err
	}
	ct, err := c.systemContainer(in.Container)
	if err != nil {
		return err
	}
	out := network.ConnectRequest{Container: ct.ID}
	if in.EndpointConfig != nil {
		if out.EndpointConfig, err = c.endpoint(in.EndpointConfig); err != nil {
			return err
		}
	}
	return c.forwardJSON(http.MethodPost, "/networks/"+nw.ID+"/connect", nil, out)
}

func (c *call) networkDisconnect() error {
	nw, err := c.network(c.route.ref)
	if err != nil {
		return err
	}
	var in network.DisconnectRequest
	if err := c.decode(&in); err != nil {
		return err
	}
	ct, err := c.systemContainer(in.Container)
	if err != nil {
		return err
	}
	return c.forwardJSON(http.MethodPost, "/networks/"+nw.ID+"/disconnect", nil, network.DisconnectRequest{Container: ct.ID, Force: in.Force})
}

// endpoint copies what a container may ask for in a network. Fixed addresses
// and driver options (they can set sysctls) are refused.
func (c *call) endpoint(in *network.EndpointSettings) (*network.EndpointSettings, error) {
	if in == nil {
		return nil, nil //nolint:nilnil // no settings are fine
	}
	rest := *in
	out := &network.EndpointSettings{Aliases: in.Aliases, GwPriority: in.GwPriority}
	for _, l := range in.Links {
		name, _, _ := strings.Cut(l, ":")
		if !c.ownContainerName(name) {
			return nil, forbidden("Link %q ist nicht erlaubt", l)
		}
		out.Links = append(out.Links, l)
	}
	rest.Aliases, rest.Links, rest.GwPriority = nil, nil, 0
	// Set by Docker, sent back by clients that copy an inspect answer.
	rest.NetworkID, rest.EndpointID, rest.DNSNames = "", "", nil
	if f := setField(rest); f != "" {
		return nil, forbidden("Netzwerkangabe %s ist nicht erlaubt", f)
	}
	return out, nil
}

// ownVolume reports whether a container may mount the volume. Anonymous
// volumes have a random name; they belong to the customer if his containers
// use them and nobody else does (compose moves them to the new container).
func (c *call) ownVolume(name string) (bool, error) {
	if c.pol.Hidden.volume(name) {
		return false, nil
	}
	if c.ownName(name) {
		return true, nil
	}
	if !idRE.MatchString(name) {
		return false, nil
	}
	q := filterQuery(map[string][]string{"volume": {name}})
	q.Set("all", "1")
	return c.onlyOwnContainers(q)
}

func (c *call) volumeRef() (string, error) {
	ok, err := c.ownVolume(c.route.ref)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", notFound("volume", c.route.ref)
	}
	return c.route.ref, c.thaw(nil, c.route.ref)
}

func hideVolume(v *volume.Volume) {
	v.Mountpoint, v.Status, v.ClusterVolume = "", nil, nil
}

func (c *call) volumeInspect() error {
	name, err := c.volumeRef()
	if err != nil {
		return err
	}
	var v volume.Volume
	if err := c.get("/volumes/"+name, nil, &v); errors.Is(err, errMissing) {
		return notFound("volume", name)
	} else if err != nil {
		return err
	}
	hideVolume(&v)
	return c.ok(v)
}

func (c *call) volumeList() error {
	f, err := c.filters("name", "label", "driver", "dangling")
	if err != nil {
		return err
	}
	var all volume.ListResponse
	if err := c.get("/volumes", filterQuery(f), &all); errors.Is(err, errMissing) {
		return forbidden("ungültiger Filter")
	} else if err != nil {
		return err
	}
	return c.ok(volume.ListResponse{Volumes: c.keepVolumes(all.Volumes), Warnings: []string{}})
}

func (c *call) keepVolumes(all []volume.Volume) []volume.Volume {
	out := make([]volume.Volume, 0, len(all))
	for _, v := range all {
		if c.ownName(v.Name) && !c.pol.Hidden.volume(v.Name) {
			hideVolume(&v)
			out = append(out, v)
		}
	}
	return out
}

func (c *call) volumeCreate() error {
	var in volume.CreateRequest
	if err := c.decode(&in); err != nil {
		return err
	}
	if !c.ownName(in.Name) || c.pol.Hidden.volume(in.Name) {
		return forbidden("dieser Volume-Name ist nicht erlaubt")
	}
	if err := c.thaw(in.Labels, in.Name); err != nil {
		return err
	}
	// The driver "local" can mount host paths and network shares by options.
	if in.Driver != "" && in.Driver != "local" || len(in.DriverOpts) > 0 || in.ClusterVolumeSpec != nil {
		return forbidden("Volume-Treiber und -Optionen (driver, driver_opts) sind nicht erlaubt")
	}
	if err := c.labels(in.Labels); err != nil {
		return err
	}
	var v volume.Volume
	if err := c.change("/volumes/create", nil, volume.CreateRequest{Name: in.Name, Driver: "local", Labels: in.Labels}, &v); err != nil {
		return err
	}
	hideVolume(&v)
	writeJSON(c.w, http.StatusCreated, v)
	return nil
}

func (c *call) volumeRemove() error {
	name, err := c.volumeRef()
	if err != nil {
		return err
	}
	return c.forward(http.MethodDelete, "/volumes/"+name, c.pick("force"))
}

// labels refuses labels that CON10ER or Docker give a meaning of their own.
func (c *call) labels(labels map[string]string) error {
	if p, ok := labels[projectLabel]; ok && !c.ownName(p) {
		return forbidden("Label %s gehört nicht zu diesem Konto", projectLabel)
	}
	for k := range labels {
		helper := c.pol.System && k != OwnerLabel && strings.HasPrefix(k, "io.con10er.")
		if reservedLabel(k) && !helper {
			return forbidden("Label %q ist reserviert", k)
		}
	}
	return nil
}

func reservedLabel(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	return strings.HasPrefix(k, "io.con10er.") ||
		strings.HasPrefix(k, "com.docker.") && !strings.HasPrefix(k, "com.docker.compose.")
}
