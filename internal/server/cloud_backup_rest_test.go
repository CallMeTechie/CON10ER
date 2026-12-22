package server

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/callmetechie/con10er/internal/restic"
)

// The example of the documentation of Amazon S3 ("GET Object", Signature
// Version 4) signs another set of headers; the vector for listing a bucket
// has exactly the ones used here.
func TestS3Signature(t *testing.T) {
	r := restic.Repository{AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	got := s3Authorization(r, "us-east-1", "GET", "/", "max-keys=2&prefix=J", "examplebucket.s3.amazonaws.com",
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "20130524T000000Z", "20130524")
	if !strings.HasSuffix(got, "Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7") {
		t.Error(got)
	}
	for host, want := range map[string]string{"s3.eu-central-1.amazonaws.com": "eu-central-1", "s3.amazonaws.com": "us-east-1", "minio.example.net": "us-east-1"} {
		if g := s3Region(host); g != want {
			t.Errorf("%s: %s", host, g)
		}
	}
	if g := s3Escape("a b/ü", true); g != "a%20b/%C3%BC" {
		t.Error(g)
	}
}

type restFiles struct {
	mu    sync.Mutex
	files []string
	keep  bool // refuses to delete
}

func (f *restFiles) drop(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keep {
		return http.StatusForbidden
	}
	i := slices.Index(f.files, name)
	if i < 0 {
		return http.StatusNotFound
	}
	f.files = slices.Delete(f.files, i, i+1)
	return http.StatusNoContent
}

// TestDropRepoRest: with the last backup of a customer the settings go too,
// and nothing beside them.
func TestDropRepoRest(t *testing.T) {
	key := strings.Repeat("ab", 32)
	const mine, other = "c10/con10er-cloud-t1/", "c10/con10er-cloud-t10/"
	h := &handlers{}
	s3 := &restFiles{files: []string{mine + "config", mine + "keys/" + key, mine + "index/" + key, other + "config", "c10/config"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") {
			w.WriteHeader(403)
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(s3.drop(strings.TrimPrefix(r.URL.Path, "/bucket/")))
			return
		}
		type object struct{ Key string }
		var out struct {
			XMLName     xml.Name `xml:"ListBucketResult"`
			Contents    []object
			IsTruncated bool
		}
		s3.mu.Lock()
		for _, f := range s3.files {
			if strings.HasPrefix(f, r.URL.Query().Get("prefix")) && r.URL.Path == "/bucket" {
				if len(out.Contents) == 2 {
					out.IsTruncated = true
					break
				}
				out.Contents = append(out.Contents, object{f})
			}
		}
		s3.mu.Unlock()
		_ = xml.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	repo := restic.Repository{Kind: restic.KindS3, Endpoint: srv.URL, Bucket: "bucket", Prefix: "c10/con10er-cloud-t1", AccessKeyID: "AK", SecretAccessKey: "x"}
	if err := h.dropRepoRest(t.Context(), &resticRun{repo: repo}, "t1"); err != nil || !slices.Equal(s3.files, []string{other + "config", "c10/config"}) {
		t.Errorf("s3: %v %v", err, s3.files)
	}
	repo.Prefix = "c10"
	if err := h.dropRepoRest(t.Context(), &resticRun{repo: repo}, "t1"); err == nil || len(s3.files) != 2 {
		t.Errorf("the whole target: %v %v", err, s3.files)
	}

	rs := &restFiles{files: []string{"config", "keys/" + key}}
	rsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "op" || p != "pw" {
			w.WriteHeader(401)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/c10/con10er-cloud-t1/")
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(rs.drop(name))
		case name == "keys/":
			_, _ = w.Write([]byte(`[{"name":"` + key + `","size":1},{"name":"../config","size":1}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer rsrv.Close()
	rest := restic.Repository{Kind: restic.KindREST, RESTURL: strings.Replace(rsrv.URL, "//", "//op@", 1) + "/c10/con10er-cloud-t1", RESTPassword: "pw"}
	if err := h.dropRepoRest(t.Context(), &resticRun{repo: rest}, "t1"); err != nil || len(rs.files) != 0 {
		t.Errorf("rest: %v %v", err, rs.files)
	}
	rs.files, rs.keep = []string{"config", "keys/" + key}, true
	if err := h.dropRepoRest(t.Context(), &resticRun{repo: rest}, "t1"); err == nil {
		t.Error("append-only server: no error")
	}

	b := sftpDropBatch(restic.Repository{Kind: restic.KindSFTP, Path: `/srv/my "backups"/con10er-cloud-t1`})
	if !strings.HasPrefix(b, `cd "/srv/my \"backups\"/con10er-cloud-t1"`+"\n") || !strings.HasSuffix(b, "cd ..\nrmdir \"con10er-cloud-t1\"\n") ||
		strings.Contains(b, "snapshots/*") || strings.Contains(b, "data/*") {
		t.Error(b)
	}
	if err := h.dropRepoRest(t.Context(), &resticRun{repo: restic.Repository{Kind: restic.KindB2}}, "t1"); err == nil {
		t.Error("b2: no word about the rest")
	}
}

// What the probe of a host says about IPv6 and time servers is a hint, never
// a reason to refuse the host.
func TestCloudProbeFindings(t *testing.T) {
	codes := func(text string) string {
		p, h := cloudProbeFindings(text)
		var out []string
		for _, m := range p {
			out = append(out, "!"+m.Code)
		}
		for _, m := range h {
			out = append(out, m.Code)
		}
		return strings.Join(out, " ")
	}
	for text, want := range map[string]string{
		"ipv6\nntp\ndone\n":                "",
		"done\n":                           "check_ipv6 check_ntp",
		"ntp\ndone\n":                      "check_ipv6",
		"open metadata\nipv6\nntp\ndone\n": "!check_metadata",
		"open host\nipv6\nntp\ndone\n":     "check_ssh",
	} {
		if got := codes(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// The first person of a workspace ordered it; nobody "invited" them.
func TestCloudInviteText(t *testing.T) {
	for lang, want := range map[string]string{"de": "Dein Arbeitsbereich in der CON10ER Cloud ist bereit", "en": "Your workspace in CON10ER Cloud is ready"} {
		c := cloudInviteMail(lang, "Lena", "lena@example.com", "https://con10er.example/x")
		text := c.Subject + c.Heading + strings.Join(c.Paras, " ") + c.Note
		if c.Subject != want || c.Heading != want || !strings.Contains(text, "lena@example.com") || strings.Contains(text, "eingeladen") || strings.Contains(text, "invited") {
			t.Errorf("%s: %+v", lang, c)
		}
	}
}
