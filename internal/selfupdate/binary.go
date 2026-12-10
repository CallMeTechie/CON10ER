package selfupdate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// BinaryName returns the release asset of a command for this platform,
// e.g. con10er-server_0.2.1_linux_amd64.
func BinaryName(cmd, version string) string {
	return fmt.Sprintf("%s_%s_%s_%s", cmd, strings.TrimPrefix(version, "v"), runtime.GOOS, runtime.GOARCH)
}

const maxBinary = 512 << 20

// download reads an asset into memory (bounded).
func download(ctx context.Context, client *http.Client, a Asset, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "con10er")
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s laden: %w", a.Name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s laden: HTTP %d", a.Name, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s laden: %w", a.Name, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s ist zu groß", a.Name)
	}
	return b, nil
}

// FetchVerifiedBinary downloads the binary of cmd for this platform from rel
// and checks it: the Sigstore bundle of SHA256SUMS and of the binary must be
// valid signatures of the release workflow, and the binary's checksum must
// be listed in SHA256SUMS.
func FetchVerifiedBinary(ctx context.Context, client *http.Client, v Verifier, rel Release, cmd string) ([]byte, error) {
	version := rel.Version()
	name := BinaryName(cmd, version)
	need := []string{name, name + ".sigstore.json", "SHA256SUMS", "SHA256SUMS.sigstore.json"}
	files := map[string][]byte{}
	for _, n := range need {
		a, ok := rel.Asset(n)
		if !ok {
			return nil, fmt.Errorf("das Release %s enthält %s nicht", rel.Tag, n)
		}
		limit := int64(4 << 20)
		if n == name {
			limit = maxBinary
		}
		b, err := download(ctx, client, a, limit)
		if err != nil {
			return nil, err
		}
		files[n] = b
	}
	sums := files["SHA256SUMS"]
	sumsDigest := sha256.Sum256(sums)
	if err := v.VerifyDigest(ctx, files["SHA256SUMS.sigstore.json"], hex.EncodeToString(sumsDigest[:]), version, false); err != nil {
		return nil, fmt.Errorf("SHA256SUMS: %w", err)
	}
	bin := files[name]
	binDigest := sha256.Sum256(bin)
	binHex := hex.EncodeToString(binDigest[:])
	listed, err := checksumFor(sums, name)
	if err != nil {
		return nil, err
	}
	if listed != binHex {
		return nil, fmt.Errorf("%w: Prüfsumme von %s stimmt nicht mit SHA256SUMS überein", ErrUnverified, name)
	}
	if err := v.VerifyDigest(ctx, files[name+".sigstore.json"], binHex, version, false); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return bin, nil
}

func checksumFor(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("%w: %s fehlt in SHA256SUMS", ErrUnverified, name)
}

// ReplaceExecutable writes bin next to path and renames it over path
// (atomic on the same file system). The old binary is kept as path.old for
// a manual rollback.
func ReplaceExecutable(path string, bin []byte) error {
	dir := filepath.Dir(path)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".con10er-update-*")
	if err != nil {
		return fmt.Errorf("das Verzeichnis %s ist nicht beschreibbar: %w", dir, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(bin); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), info.Mode().Perm()|0o100); err != nil {
		return err
	}
	old := path + ".old"
	_ = os.Remove(old)
	if err := os.Link(path, old); err != nil && !errors.Is(err, os.ErrExist) {
		// Hard links can fail on some file systems; the update goes on
		// without a backup copy.
		_ = err
	}
	return os.Rename(tmp.Name(), path)
}

// WritableExecutable reports whether the running binary can be replaced.
func WritableExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	f, err := os.CreateTemp(filepath.Dir(exe), ".con10er-probe-*")
	if err != nil {
		return exe, fmt.Errorf("%s ist nicht beschreibbar", filepath.Dir(exe))
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	return exe, nil
}

// FetchVerifiedSums downloads SHA256SUMS of rel and checks its Sigstore
// bundle. It returns the checksum list.
func FetchVerifiedSums(ctx context.Context, client *http.Client, v Verifier, rel Release) ([]byte, error) {
	sumsAsset, ok := rel.Asset("SHA256SUMS")
	bundleAsset, ok2 := rel.Asset("SHA256SUMS.sigstore.json")
	if !ok || !ok2 {
		return nil, fmt.Errorf("das Release %s enthält SHA256SUMS oder dessen Signatur nicht", rel.Tag)
	}
	sums, err := download(ctx, client, sumsAsset, 4<<20)
	if err != nil {
		return nil, err
	}
	bundle, err := download(ctx, client, bundleAsset, 4<<20)
	if err != nil {
		return nil, err
	}
	d := sha256.Sum256(sums)
	if err := v.VerifyDigest(ctx, bundle, hex.EncodeToString(d[:]), rel.Version(), false); err != nil {
		return nil, fmt.Errorf("SHA256SUMS: %w", err)
	}
	return sums, nil
}
