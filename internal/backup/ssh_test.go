package backup

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/restic"
)

func TestSSHKeys(t *testing.T) {
	priv, pub, err := GenerateSSHKey("con10er@box")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(priv, "OPENSSH PRIVATE KEY") || !strings.HasPrefix(pub, "ssh-ed25519 ") || !strings.HasSuffix(pub, " con10er@box") {
		t.Fatalf("generated: %q", pub)
	}
	// A pasted key is normalized; its public key stays the same.
	norm, pub2, err := NormalizeSSHKey(strings.ReplaceAll(priv, "\n", "\r\n"), "", "x")
	if err != nil || !strings.HasPrefix(pub2, strings.TrimSuffix(pub, " con10er@box")) || !strings.Contains(norm, "OPENSSH PRIVATE KEY") {
		t.Fatalf("normalize: %v %q", err, pub2)
	}
	if _, _, err := NormalizeSSHKey("not a key", "", ""); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestHostKeys(t *testing.T) {
	_, pub, err := GenerateSSHKey("")
	if err != nil {
		t.Fatal(err)
	}
	k, err := ParseHostKey("[nas]:2222 " + pub)
	if err != nil || k.Type != "ssh-ed25519" || k.Key != pub || !strings.HasPrefix(k.Fingerprint, "SHA256:") {
		t.Fatalf("known_hosts line: %v %+v", err, k)
	}
	if _, err := ParseHostKey("ssh-ed25519 AAAAbroken"); err == nil {
		t.Fatal("broken key accepted")
	}
	rsa := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQDBZ7Mt4tJrHuGpOH9tXRgVb6Q6bnOlb0fTVv8vC1g6r5tHAo6M7w1A9o3wDqgV6cHkR3c7oYz1BvTnJ6vQyPpnUb3MHx2XBV5kq3+7hrWgk5Z3P7bG6Ue5rjwlCsHbx0Gj1P0zr6P0X5Q3lGfE6h8W6g2N9g0n2Wb3H7JY5r6z+Q=="
	keys := ParseKeyscan("# nas:22 SSH-2.0-OpenSSH\nnas " + rsa + "\nnas " + pub + "\n")
	if len(keys) == 0 || keys[0].Type != "ssh-ed25519" {
		t.Fatalf("preference: %+v", keys)
	}
}

func TestSFTPProbe(t *testing.T) {
	repo := restic.Repository{Kind: restic.KindSFTP, User: "u1", Host: "box", Port: 23, Path: "/backups/c10"}
	args, batch := SFTPProbeCommand(repo)
	if args[0] != "sftp" || !strings.Contains(strings.Join(args, " "), "-P 23 u1@box") || string(batch.Data) != "-df /backups/c10\n-df\n-ls -1a /backups/c10\n" {
		t.Fatalf("command: %v %q", args, batch.Data)
	}
	out := "sftp> -df /backups/c10\nsftp> -df\n        Size         Used        Avail       (root)    %Capacity\n" +
		"   1000    400    500    500   40%\nsftp> -ls -1a /backups/c10\n/backups/c10/.\n/backups/c10/..\n/backups/c10/config\n/backups/c10/data\n"
	p := ParseSFTPProbe(out)
	if !p.HasSpace || p.TotalBytes != 1000*1024 || p.UsedBytes != 400*1024 || p.FreeBytes != 500*1024 || !p.PathExists || !p.Repository ||
		p.Entries != 2 {
		t.Fatalf("probe: %+v", p)
	}
	if p := ParseSFTPProbe("sftp> -ls -1a /x\n"); p.PathExists || p.HasSpace {
		t.Fatalf("empty probe: %+v", p)
	}
	if !IsHostKeyMismatch("@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@") || IsHostKeyMismatch("Permission denied (publickey).") {
		t.Fatal("mismatch detection")
	}
	total, used, free, ok := ParseDf("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 1000 400 600 40% /srv\n")
	if !ok || total != 1000*1024 || used != 400*1024 || free != 600*1024 {
		t.Fatalf("df: %d %d %d %v", total, used, free, ok)
	}
}

func TestTagsAndBindPaths(t *testing.T) {
	info := ParseTags([]string{"con10er", "policy:p1", "db:sqlite", "schema:16", "reason:update", "update-to:0.2.1", "bind:shop"})
	if info.Database != "sqlite" || info.Schema != 16 || info.Reason != "update" || info.UpdateTo != "0.2.1" || info.Binds[0] != "shop" {
		t.Fatalf("tags: %+v", info)
	}
	if p := BindPath("shop", "/srv/stacks/shop/uploads", "/srv/stacks/shop"); p != "/bind/shop/uploads" {
		t.Fatal(p)
	}
	if p := BindPath("shop", "/opt/shared", "/srv/stacks/shop"); p != "/bind/shop/host/opt/shared" {
		t.Fatal(p)
	}
	if err := restic.ValidateTags([]string{SchemaTag(16), DatabaseTag("postgres"), ReasonTag("schedule"), UpdateToTag("0.2.0-rc.1")}); err != nil {
		t.Fatal(err)
	}
}

func TestTarFilesStreamsSources(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "dump")
	if err := os.WriteFile(src, []byte("database copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := tarFiles(&buf, []File{{Path: "/ssh/id", Data: []byte("key")}, {Path: dir + "/con10er.db", Source: src, UID: 65532, GID: 65532,
		ParentsFromDisk: true}}); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&buf)
	seen := map[string]*tar.Header{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		seen[h.Name] = h
		if h.Name == strings.TrimPrefix(dir, "/")+"/con10er.db" {
			b, _ := io.ReadAll(tr)
			if string(b) != "database copy" || h.Uid != 65532 || h.Mode != 0o600 {
				t.Fatalf("file: %q %+v", b, h)
			}
		}
	}
	parent := seen[strings.TrimPrefix(dir, "/")+"/"]
	st, _ := os.Stat(dir)
	if parent == nil || parent.Mode != int64(st.Mode().Perm()) || seen["ssh/id"] == nil || seen["ssh/id"].Mode != 0o600 {
		t.Fatalf("headers: %+v", seen)
	}
}
