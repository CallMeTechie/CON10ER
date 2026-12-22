package cloudproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/image"
)

// hexRE are image IDs, whole or shortened. Shorter hex words are names.
var hexRE = regexp.MustCompile(`^(sha256:)?[0-9a-f]{12,64}$`)

// parseImage brings an image name into its long form with a tag or digest.
// The long form contains "/" and can never be taken for an ID.
func parseImage(s string) (reference.Named, error) {
	n, err := reference.ParseNormalizedNamed(s)
	if err != nil {
		return nil, forbidden("ungültiger Image-Name %q", s)
	}
	if d, ok := n.(reference.Digested); ok { // the digest decides, not the tag
		return reference.WithDigest(reference.TrimNamed(n), d.Digest())
	}
	return reference.TagNameOnly(n), nil
}

// image looks up an image on the host. The customer must have pulled both the
// name and the image it stands for: names are shared, and somebody else may
// have pulled a newer private image under the same name. Then the image counts
// as missing and compose pulls it with the customer's own login.
func (c *call) image(ref string) (image.InspectResponse, error) {
	var img image.InspectResponse
	missing := notFound("image", ref)
	name := ""
	if !hexRE.MatchString(ref) {
		n, err := parseImage(ref)
		if err != nil {
			return img, err
		}
		name = n.String()
		if ok, err := c.mayUse(name); err != nil {
			return img, err
		} else if !ok {
			return img, missing
		}
		ref = name
	}
	if err := c.get("/images/"+ref+"/json", nil, &img); errors.Is(err, errMissing) {
		return img, missing
	} else if err != nil {
		return img, err
	}
	if name == "" && !strings.HasPrefix(strings.TrimPrefix(img.ID, "sha256:"), strings.TrimPrefix(ref, "sha256:")) {
		return image.InspectResponse{}, missing // a name that looks like an ID
	}
	if ok, err := c.mayUse(img.ID); err != nil {
		return img, err
	} else if !ok {
		return image.InspectResponse{}, missing
	}
	return img, nil
}

func (c *call) mayUse(ref string) (bool, error) {
	if c.pol.System {
		return true, nil
	}
	ok, err := c.images.Allowed(c.r.Context(), ref)
	if err != nil {
		return false, fmt.Errorf("images of the customer: %w", err)
	}
	return ok, nil
}

// checkImage refuses settings in an image that a definition may not have
// either: Docker copies them into the container.
func checkImage(img image.InspectResponse) error {
	if img.Config == nil {
		return nil
	}
	for k := range img.Config.Labels {
		if reservedLabel(k) || strings.HasPrefix(strings.ToLower(k), "com.docker.compose.") {
			return forbidden("das Image enthält das reservierte Label %q", k)
		}
	}
	if h := img.Config.Healthcheck; h != nil && (h.Interval != slowDown(h.Interval) || h.StartInterval != slowDown(h.StartInterval)) {
		return forbidden("der Healthcheck des Images läuft öfter als einmal je Sekunde")
	}
	for target := range img.Config.Volumes {
		if !validTarget(target) {
			return forbidden("das Image enthält ein ungültiges Volume")
		}
	}
	return nil
}

// ownNames keeps the names of an image the customer pulled.
func (c *call) ownNames(names []string) ([]string, error) {
	out := []string{}
	for _, n := range names {
		p, err := parseImage(n)
		if err != nil {
			continue // "<none>:<none>"
		}
		ok, err := c.mayUse(p.String())
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, n)
		}
	}
	return out, nil
}

func (c *call) imageInspect() error {
	img, err := c.image(c.route.ref)
	if err != nil {
		return err
	}
	if img.RepoTags, err = c.ownNames(img.RepoTags); err != nil {
		return err
	}
	if !c.pol.System {
		// Kept: digests of the names the customer has, for update checks.
		img.RepoDigests = sameRepository(img.RepoDigests, img.RepoTags, c.route.ref)
	}
	img.GraphDriver, img.Identity, img.Metadata = nil, nil, image.Metadata{}
	return c.ok(img)
}

// sameRepository keeps the digests whose repository is one of the names.
func sameRepository(digests, tags []string, ref string) []string {
	repo := map[string]bool{}
	for _, n := range append([]string{ref}, tags...) {
		if p, err := parseImage(n); err == nil && !hexRE.MatchString(n) {
			repo[p.Name()] = true
		}
	}
	out := []string{}
	for _, d := range digests {
		if p, err := parseImage(d); err == nil && repo[p.Name()] {
			out = append(out, d)
		}
	}
	return out
}

func (c *call) imageHistory() error {
	img, err := c.image(c.route.ref)
	if err != nil {
		return err
	}
	var items []image.HistoryResponseItem
	if err := c.get("/images/"+img.ID+"/history", nil, &items); err != nil {
		return err
	}
	for i := range items {
		items[i].Tags = nil
	}
	return c.ok(items)
}

func (c *call) imageList() error {
	f, err := c.filters("reference", "dangling", "label")
	if err != nil {
		return err
	}
	q := filterQuery(f)
	if v := c.query.Get("all"); v != "" {
		q.Set("all", v)
	}
	var all []image.Summary
	if err := c.get("/images/json", q, &all); errors.Is(err, errMissing) {
		return forbidden("ungültiger Filter")
	} else if err != nil {
		return err
	}
	list, err := c.keepImages(all)
	if err != nil {
		return err
	}
	return c.ok(list)
}

func (c *call) keepImages(all []image.Summary) ([]image.Summary, error) {
	out := make([]image.Summary, 0, len(all))
	for _, img := range all {
		ok, err := c.mayUse(img.ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if img.RepoTags, err = c.ownNames(img.RepoTags); err != nil {
			return nil, err
		}
		if !c.pol.System {
			img.RepoDigests = sameRepository(img.RepoDigests, img.RepoTags, "")
			// How many containers of all customers use the image.
			img.Containers, img.SharedSize, img.Manifests = -1, -1, nil
		}
		out = append(out, img)
	}
	return out, nil
}

// checkRegistry refuses registries that are not public names: Docker would
// connect to services of the host or its network. Names that resolve to such
// addresses must be stopped by the firewall of the host.
func checkRegistry(n reference.Named) error {
	host := reference.Domain(n)
	if i := strings.LastIndex(host, ":"); i >= 0 && !strings.HasSuffix(host, "]") {
		host = host[:i]
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	_, err := netip.ParseAddr(host)
	last := host[strings.LastIndex(host, ".")+1:]
	if err == nil || !strings.Contains(host, ".") || last == "" || last[0] >= '0' && last[0] <= '9' ||
		last == "localhost" || last == "local" || last == "internal" || last == "lan" || last == "arpa" {
		return forbidden("Registry %q ist nicht erlaubt, nur öffentliche Adressen", reference.Domain(n))
	}
	return nil
}

// maxAuth bounds the registry login a customer sends along.
const maxAuth = 16 << 10

func (c *call) registryAuth(req *http.Request) error {
	if a := c.r.Header.Get("X-Registry-Auth"); len(a) > maxAuth {
		return forbidden("Anmeldung an der Registry ist zu lang")
	} else if a != "" {
		req.Header.Set("X-Registry-Auth", a)
	}
	return nil
}

func (c *call) distribution() error {
	n, err := parseImage(c.route.ref)
	if err != nil {
		return err
	}
	if err := checkRegistry(n); err != nil {
		return err
	}
	req, err := c.request(http.MethodGet, "/distribution/"+n.String()+"/json", nil, nil)
	if err != nil {
		return err
	}
	if err := c.registryAuth(req); err != nil {
		return err
	}
	return c.send(req)
}

// imagePull pulls one image and records it for the customer. Import
// (fromSrc) and pulling all tags do not exist.
func (c *call) imagePull() error {
	if c.pol.NoPull != "" && !c.pol.System {
		return forbidden("%s", c.pol.NoPull)
	}
	name, tag := c.query.Get("fromImage"), c.query.Get("tag")
	if name == "" || c.query.Has("fromSrc") {
		return forbidden("nur das Laden aus einer Registry ist erlaubt")
	}
	switch {
	case strings.HasPrefix(tag, "sha256:"):
		name += "@" + tag
	case tag != "":
		name += ":" + tag
	}
	n, err := parseImage(name)
	if err != nil {
		return err
	}
	if err := checkRegistry(n); err != nil {
		return err
	}
	q := url.Values{"fromImage": {n.Name()}}
	if t, ok := n.(reference.Tagged); ok {
		q.Set("tag", t.Tag())
	} else if d, ok := n.(reference.Digested); ok {
		q.Set("tag", d.Digest().String())
	}
	if pf := c.query.Get("platform"); pf != "" {
		if !platformRE.MatchString(pf) {
			return forbidden("unbekannte Plattform")
		}
		q.Set("platform", pf)
	}
	req, err := c.request(http.MethodPost, "/images/create", q, nil)
	if err != nil {
		return err
	}
	if err := c.registryAuth(req); err != nil {
		return err
	}
	res, err := c.transport.RoundTrip(req)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return c.relay(res)
	}
	defer func() { _ = res.Body.Close() }()
	return c.pullProgress(n, res)
}

// pullProgress passes the progress on. The status 200 says nothing about the
// pull: only the digest the registry answered with, and no error after it,
// proves that the customer may have the image.
func (c *call) pullProgress(n reference.Named, res *http.Response) error {
	c.w.Header().Set("Content-Type", "application/json")
	c.w.WriteHeader(http.StatusOK)
	out := flushWriter{c.w}
	digest, failed := "", false
	lines := bufio.NewScanner(res.Body)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := bytes.TrimSpace(lines.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg struct {
			Status      string          `json:"status"`
			ID          string          `json:"id"`
			Error       json.RawMessage `json:"error"`
			ErrorDetail json.RawMessage `json:"errorDetail"`
		}
		if err := json.Unmarshal(line, &msg); err != nil || msg.Error != nil || msg.ErrorDetail != nil {
			failed = true
		}
		if d, ok := strings.CutPrefix(msg.Status, "Digest: "); ok && msg.ID == "" {
			digest = strings.TrimSpace(d)
		}
		if _, err := out.Write(append(hostPath.ReplaceAll(line, []byte("…")), '\r', '\n')); err != nil {
			// The client is gone, Docker stops the pull. With the digest the
			// image is there and has to count.
			break
		}
	}
	if failed || digest == "" && lines.Err() != nil || c.pol.System {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.r.Context()), 30*time.Second)
	defer cancel()
	c.r = c.r.WithContext(ctx)
	if err := c.recordPull(n, digest); err != nil {
		c.log.Warn("cloud proxy could not record a pull", "tenant", c.pol.TenantID, "error", err)
		msg := "CON10ER Cloud: Das Image konnte nicht zugeordnet werden. Bitte noch einmal versuchen."
		_ = json.NewEncoder(out).Encode(map[string]any{"error": msg, "errorDetail": map[string]string{"message": msg}})
	}
	return nil
}

// recordPull tells Images about a finished pull, if the name still stands for
// the digest this pull got.
func (c *call) recordPull(n reference.Named, digest string) error {
	if digest == "" {
		return errors.New("pull without a digest")
	}
	var img image.InspectResponse
	if err := c.get("/images/"+n.String()+"/json", nil, &img); err != nil {
		return err
	}
	for _, d := range img.RepoDigests {
		p, err := parseImage(d)
		if err == nil && p.Name() == n.Name() && strings.HasSuffix(p.String(), "@"+digest) {
			return c.images.Pulled(c.r.Context(), n.String(), img.ID)
		}
	}
	return fmt.Errorf("%s has moved on from %s", n, digest)
}
