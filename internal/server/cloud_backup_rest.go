package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/restic"
)

// restic keeps the settings of a repository when its last backup is gone.
// dropRepoRest removes them as well, as far as the kind of the target lets
// it: SFTP with the folder, S3 every object, REST the files (the server keeps
// empty folders). There is nothing to do that with for Backblaze B2.

var (
	errRepoRestKind = errors.New("this kind of target keeps the settings of the repository")
	repoFileRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func (h *handlers) dropRepoRest(ctx context.Context, rr *resticRun, tenantID string) error {
	// Only ever the place of this one customer.
	name := cloudRepoName(tenantID)
	hc := &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	switch r := rr.repo; r.Kind {
	case restic.KindS3:
		if path.Base(r.Prefix) != name {
			return fmt.Errorf("unexpected place %q", r.Prefix)
		}
		return s3DropPrefix(ctx, hc, r)
	case restic.KindREST:
		if u, err := url.Parse(r.RESTURL); err != nil || path.Base(u.Path) != name {
			return errors.New("unexpected place")
		}
		return restDropRepo(ctx, hc, r)
	case restic.KindSFTP:
		if path.Base(r.Path) != name {
			return fmt.Errorf("unexpected place %q", r.Path)
		}
		if r.SSHPrivateKey == "" {
			return errRepoRestKind
		}
		ex := &backup.ContainerExecutor{Client: rr.client, Image: h.backupImage(), Entrypoint: sftpDropCommand(r), Files: backup.SFTPFiles(r),
			Labels: map[string]string{"io.con10er.purpose": "cloud-backup"}}
		var exec restic.Executor = ex
		if h.opts.BackupExecutor != nil {
			exec = h.opts.BackupExecutor(rr.client, ex)
		}
		var stderr strings.Builder
		code, err := exec.Execute(ctx, restic.Command{Stdin: strings.NewReader(sftpDropBatch(r)), Stdout: io.Discard, Stderr: &stderr})
		if err == nil && code != 0 {
			err = &helperError{code: code, text: lastLines(stderr.String(), 5)}
		}
		return err
	}
	return errRepoRestKind
}

func sftpDropCommand(r restic.Repository) []string {
	args := append([]string{"sftp", "-b", "-", "-q"}, restic.SSHOptions(restic.SSHKeyFile, restic.SSHKnownHostsFile)...)
	host := r.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if r.User != "" {
		host = r.User + "@" + host
	}
	return append(args, "-P", fmt.Sprint(r.SFTPPort()), host)
}

// sftpDropBatch empties the folder of a repository without backups. Folders
// only go when nothing is in them; a leading "-" goes on after an error.
func sftpDropBatch(r restic.Repository) string {
	quote := func(s string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"` }
	var b strings.Builder
	b.WriteString("cd " + quote(r.Path) + "\n-rm config\n-rm keys/*\n-rm locks/*\n-rm index/*\n")
	for i := range 256 {
		fmt.Fprintf(&b, "-rmdir data/%02x\n", i)
	}
	for _, d := range []string{"data", "index", "keys", "locks", "snapshots"} {
		b.WriteString("-rmdir " + d + "\n")
	}
	b.WriteString("cd ..\nrmdir " + quote(path.Base(r.Path)) + "\n")
	return b.String()
}

// ---- REST server ----

func restDropRepo(ctx context.Context, hc *http.Client, r restic.Repository) error {
	base, err := url.Parse(r.RESTURL)
	if err != nil {
		return errors.New("invalid address")
	}
	user := base.User.Username()
	base.User = nil
	do := func(method string, out any, parts ...string) error {
		dir := *base
		for _, p := range parts {
			dir = *dir.JoinPath(url.PathEscape(p))
		}
		u := dir.String()
		if out != nil {
			u += "/"
		}
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/vnd.x.restic.rest.v2")
		if user != "" || r.RESTPassword != "" {
			req.SetBasicAuth(user, r.RESTPassword)
		}
		res, err := hc.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		switch {
		case res.StatusCode == http.StatusNotFound:
			return nil
		case res.StatusCode/100 != 2:
			return fmt.Errorf("%s %s: %s", method, strings.Join(parts, "/"), res.Status)
		case out != nil:
			return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
		}
		return nil
	}
	// The key last: without the settings nothing can be opened, and a second
	// try finds the rest.
	for _, kind := range []string{"locks", "index", "keys"} {
		var files []struct {
			Name string `json:"name"`
		}
		if err := do(http.MethodGet, &files, kind); err != nil {
			return err
		}
		for _, f := range files {
			if !repoFileRe.MatchString(f.Name) {
				continue
			}
			if err := do(http.MethodDelete, nil, kind, f.Name); err != nil {
				return err
			}
		}
	}
	return do(http.MethodDelete, nil, "config")
}

// ---- S3 ----

// s3DropPrefix deletes every object below the prefix of r. restic addresses
// buckets by path as well.
func s3DropPrefix(ctx context.Context, hc *http.Client, r restic.Repository) error {
	prefix := strings.Trim(r.Prefix, "/") + "/"
	for range 1000 {
		var list struct {
			Contents []struct {
				Key string `xml:"Key"`
			} `xml:"Contents"`
			IsTruncated bool `xml:"IsTruncated"`
		}
		if err := s3Do(ctx, hc, r, http.MethodGet, "", url.Values{"list-type": {"2"}, "prefix": {prefix}}, &list); err != nil {
			return err
		}
		for _, o := range list.Contents {
			if !strings.HasPrefix(o.Key, prefix) {
				return fmt.Errorf("unexpected object %q", o.Key)
			}
			if err := s3Do(ctx, hc, r, http.MethodDelete, o.Key, nil, nil); err != nil {
				return err
			}
		}
		if !list.IsTruncated || len(list.Contents) == 0 {
			return nil
		}
	}
	return errors.New("too many objects")
}

// s3Do sends one request signed with AWS Signature Version 4.
func s3Do(ctx context.Context, hc *http.Client, r restic.Repository, method, key string, query url.Values, out any) error {
	u, err := url.Parse(strings.TrimRight(r.Endpoint, "/"))
	if err != nil {
		return errors.New("invalid address")
	}
	// Amazon answers for a bucket only in its own region.
	region := r.Region
	if region == "" {
		region = s3Region(u.Hostname())
	}
	uri := "/" + s3Escape(r.Bucket, false)
	if key != "" {
		uri += "/" + s3Escape(key, true)
	}
	u.Path, u.RawPath = "/"+r.Bucket, uri
	if key != "" {
		u.Path += "/" + key
	}
	u.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20")
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return errors.New("invalid address")
	}
	sum := sha256.Sum256(nil)
	empty, now := hex.EncodeToString(sum[:]), time.Now().UTC()
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", empty)
	req.Header.Set("Authorization", s3Authorization(r, region, method, uri, u.RawQuery, u.Host, empty, stamp, day))
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("S3 %s: %s", method, res.Status)
	}
	if out != nil {
		return xml.NewDecoder(bytes.NewReader(body)).Decode(out)
	}
	return nil
}

func s3Authorization(r restic.Repository, region, method, uri, query, host, payload, stamp, day string) string {
	const signed = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{method, uri, query, "host:" + host, "x-amz-content-sha256:" + payload, "x-amz-date:" + stamp, "", signed, payload}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(canonical))
	text := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	mac := func(key []byte, s string) []byte {
		m := hmac.New(sha256.New, key)
		_, _ = io.WriteString(m, s)
		return m.Sum(nil)
	}
	k := []byte("AWS4" + r.SecretAccessKey)
	for _, part := range []string{day, region, "s3", "aws4_request"} {
		k = mac(k, part)
	}
	return "AWS4-HMAC-SHA256 Credential=" + r.AccessKeyID + "/" + scope + ", SignedHeaders=" + signed + ", Signature=" + hex.EncodeToString(mac(k, text))
}

var s3HostRegionRe = regexp.MustCompile(`^s3[.-]([a-z]{2}(?:-[a-z]+)+-\d)\.`)

func s3Region(host string) string {
	if m := s3HostRegionRe.FindStringSubmatch(host); m != nil {
		return m[1]
	}
	return "us-east-1"
}

// s3Escape is the encoding the signature wants: everything but unreserved
// characters, and slashes only when they separate folders.
func s3Escape(s string, slash bool) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0 || slash && c == '/' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
