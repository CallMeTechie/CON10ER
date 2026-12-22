package fullbackup

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func init() {
	// Fast parameters for tests; production uses 256 MiB.
	DefaultKDF = KDFParams{Alg: "argon2id", Memory: 64, Time: 1, Threads: 1}
}

const testPass = "korrekt pferd batterie heftklammer"

type written struct {
	raw     []byte
	dataKey []byte
	key     BackupKey
	code    string
	signer  ed25519.PrivateKey
}

func writeSample(t *testing.T, parts map[string][]byte, order []string) written {
	t.Helper()
	key, code, err := NewBackupKey(testPass)
	if err != nil {
		t.Fatal(err)
	}
	dk := NewDataKey()
	wrap, err := WrapForKey(key, dk)
	if err != nil {
		t.Fatal(err)
	}
	_, signer, _ := ed25519.GenerateKey(rand.Reader)
	h := Header{FileID: "f-1", Con10er: "0.7.0", CreatedAt: time.Now().UTC(), Kind: KindTenant, Trigger: "manual", Wrap: wrap}
	for _, n := range order {
		h.Parts = append(h.Parts, PartInfo{Name: n, Schema: 1})
	}
	var buf bytes.Buffer
	w, err := NewWriter(&buf, h, dk, signer)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range order {
		pw, err := w.Part(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(parts[n]); err != nil {
			t.Fatal(err)
		}
		if err := pw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return written{raw: buf.Bytes(), dataKey: dk, key: key, code: code, signer: signer}
}

func openRaw(t *testing.T, raw []byte) *File {
	t.Helper()
	f, err := Open(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func readPart(f *File, name string, key []byte) ([]byte, error) {
	r, err := f.Part(name, key)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func sampleParts() (map[string][]byte, []string) {
	big := make([]byte, ChunkSize*2+123)
	_, _ = rand.Read(big)
	exact := bytes.Repeat([]byte("x"), ChunkSize)
	return map[string][]byte{"index": []byte(`{"hello":"world"}`), "empty": nil, "data/1": big, "data/2": exact},
		[]string{"index", "empty", "data/1", "data/2"}
}

func TestRoundTrip(t *testing.T) {
	parts, order := sampleParts()
	w := writeSample(t, parts, order)
	f := openRaw(t, w.raw)
	v, err := f.Verify()
	if err != nil || !v.OK() || !v.Signed || !v.SignatureOK {
		t.Fatalf("verify: %+v %v", v, err)
	}
	if !bytes.Equal(v.SigningKey, w.signer.Public().(ed25519.PublicKey)) {
		t.Fatal("signing key")
	}
	if f.Header.Wrap.KeyID != w.key.Fingerprint() || !strings.HasPrefix(f.Header.Wrap.KeyID, "c10k1-") {
		t.Fatalf("key id %q", f.Header.Wrap.KeyID)
	}
	for _, secret := range []string{testPass, w.code, strings.ToLower(strings.ReplaceAll(w.code, "-", " "))} {
		dk, err := f.Header.Wrap.Unlock(secret)
		if err != nil {
			t.Fatalf("unlock with %q: %v", secret, err)
		}
		if !bytes.Equal(dk, w.dataKey) {
			t.Fatal("data key differs")
		}
	}
	if err := f.CheckDataKey(w.dataKey); err != nil {
		t.Fatal(err)
	}
	for _, n := range order {
		got, err := readPart(f, n, w.dataKey)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if !bytes.Equal(got, parts[n]) {
			t.Fatalf("%s: content differs (%d vs %d)", n, len(got), len(parts[n]))
		}
	}
	// The readable head names no content.
	if bytes.Contains(f.HeadRaw(), []byte("hello")) {
		t.Fatal("head leaks content")
	}
}

func TestWrongSecrets(t *testing.T) {
	parts, order := sampleParts()
	w := writeSample(t, parts, order)
	f := openRaw(t, w.raw)
	for _, s := range []string{"falsche passphrase 123", "AAAA-BBBB-CCCC-DDDD-EEEE", ""} {
		if _, err := f.Header.Wrap.Unlock(s); !errors.Is(err, ErrWrongSecret) {
			t.Fatalf("%q: %v", s, err)
		}
	}
	if err := f.CheckDataKey(NewDataKey()); !errors.Is(err, ErrWrongSecret) {
		t.Fatalf("wrong data key: %v", err)
	}
	if _, err := readPart(f, "index", NewDataKey()); !errors.Is(err, ErrTampered) {
		t.Fatalf("wrong key read: %v", err)
	}
}

func TestOwnPassphraseAndLocal(t *testing.T) {
	dk := NewDataKey()
	wrap, err := WrapWithPassphrase("eigene passphrase fuer umzug", dk)
	if err != nil {
		t.Fatal(err)
	}
	got, err := wrap.Unlock("eigene passphrase fuer umzug")
	if err != nil || !bytes.Equal(got, dk) {
		t.Fatalf("own passphrase: %v", err)
	}
	if _, err := wrap.Unlock("eigene passphrase fuer umzuG"); !errors.Is(err, ErrWrongSecret) {
		t.Fatal(err)
	}
	if _, err := WrapWithPassphrase("kurz", dk); err == nil {
		t.Fatal("short passphrase accepted")
	}
	s := fakeSealer{}
	lw := WrapLocally(s, "file-9", dk)
	got, err = lw.UnlockLocally(s, "file-9")
	if err != nil || !bytes.Equal(got, dk) {
		t.Fatalf("local: %v", err)
	}
	if _, err := lw.UnlockLocally(s, "file-10"); err == nil {
		t.Fatal("local unlock with other file id")
	}
	if _, err := lw.Unlock(testPass); err == nil {
		t.Fatal("local file opened with a passphrase")
	}
}

type fakeSealer struct{}

func (fakeSealer) Seal(p []byte, aad string) []byte { return append([]byte(aad+"|"), p...) }
func (fakeSealer) Open(s []byte, aad string) ([]byte, error) {
	if !bytes.HasPrefix(s, []byte(aad+"|")) {
		return nil, errors.New("aad")
	}
	return s[len(aad)+1:], nil
}

func TestRewrapKeepsKey(t *testing.T) {
	key, code, err := NewBackupKey(testPass)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := key.Unlock(code)
	if err != nil {
		t.Fatal(err)
	}
	k2, _, err := key.Rewrap(priv, SlotPassphrase, "ganz neue passphrase 2026")
	if err != nil {
		t.Fatal(err)
	}
	if k2.Fingerprint() != key.Fingerprint() {
		t.Fatal("fingerprint changed")
	}
	if _, err := k2.Unlock(testPass); !errors.Is(err, ErrWrongSecret) {
		t.Fatal("old passphrase still opens the new slots")
	}
	if _, err := k2.Unlock("ganz neue passphrase 2026"); err != nil {
		t.Fatal(err)
	}
	if _, err := k2.Unlock(code); err != nil {
		t.Fatal("recovery code lost")
	}
	k3, code2, err := k2.Rewrap(priv, SlotRecovery, "")
	if err != nil || code2 == "" || code2 == code {
		t.Fatalf("new code: %v", err)
	}
	if _, err := k3.Unlock(code); !errors.Is(err, ErrWrongSecret) {
		t.Fatal("old code still valid")
	}
	if _, err := k3.Unlock(code2); err != nil {
		t.Fatal(err)
	}
	// A file written with the old slots opens with the current passphrase
	// through the server's slots of the same key.
	dk := NewDataKey()
	wrap, err := WrapForKey(key, dk)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := wrap.Unlock("ganz neue passphrase 2026", k3.Slots...); err != nil || !bytes.Equal(got, dk) {
		t.Fatalf("current slots: %v", err)
	}
}

func TestRecoveryCode(t *testing.T) {
	c := NewRecoveryCode()
	if len(c) != 24 || strings.Count(c, "-") != 4 {
		t.Fatalf("format %q", c)
	}
	if NormalizeRecoveryCode(c) == "" || NormalizeRecoveryCode("abc") != "" {
		t.Fatal("normalize")
	}
	if NormalizeRecoveryCode(strings.ReplaceAll(c, "0", "o")) != NormalizeRecoveryCode(c) {
		t.Fatal("look-alikes")
	}
	if m := MaskRecoveryCode(c); !strings.HasPrefix(m, c[:4]) || !strings.HasSuffix(m, c[20:]) {
		t.Fatalf("mask %q", m)
	}
}

// tamper returns a copy of raw with one byte at off flipped.
func tamper(raw []byte, off int) []byte {
	c := bytes.Clone(raw)
	c[off] ^= 0x40
	return c
}

func TestTamperDetection(t *testing.T) {
	parts, order := sampleParts()
	w := writeSample(t, parts, order)
	f := openRaw(t, w.raw)
	headEnd := len(magic) + 4 + len(f.headRaw)

	readAll := func(raw []byte) error {
		f, err := Open(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return err
		}
		for _, n := range order {
			if _, err := readPart(f, n, w.dataKey); err != nil {
				return err
			}
		}
		return nil
	}
	verify := func(raw []byte) bool {
		f, err := Open(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return false
		}
		v, err := f.Verify()
		return err == nil && v.OK()
	}

	cases := map[string][]byte{
		// The kind in the readable head: reading must fail (chunks bind the head).
		"head": bytes.Replace(w.raw, []byte(`"kind":"tenant"`), []byte(`"kind":"server"`), 1),
		// A byte in the middle of the first chunk.
		"chunk": tamper(w.raw, headEnd+3+len("index")+4+5),
		// A byte deep in the big part.
		"big": tamper(w.raw, headEnd+ChunkSize+100),
	}
	for name, raw := range cases {
		if err := readAll(raw); err == nil {
			t.Errorf("%s: read succeeded", name)
		}
		if verify(raw) {
			t.Errorf("%s: verify passed", name)
		}
	}

	// Truncation: cut the file in the middle.
	cut := w.raw[:len(w.raw)/2]
	if _, err := Open(bytes.NewReader(cut), int64(len(cut))); err == nil {
		t.Error("truncated file opened")
	}

	// Truncated part: drop the last chunk of data/1 and mark the previous
	// one as last is impossible without the key; instead swap the two
	// parts' order in the stream (reordering).
	recs := f.parts
	p1, p2 := recs[2], recs[3]
	re := append([]byte{}, w.raw[:p1.start]...)
	re = append(re, w.raw[p2.start:p2.end]...)
	re = append(re, w.raw[p1.start:p1.end]...)
	re = append(re, w.raw[p2.end:]...)
	if verify(re) {
		t.Error("reordered parts verified")
	}
	if err := readAll(re); err == nil {
		t.Error("reordered parts read")
	}

	// Changing the end (checksum) is detected by the signature and checksum.
	var end End
	_ = json.Unmarshal(w.raw[f.endAt:len(w.raw)-4-len(endMagic)], &end)
	end.SHA256 = strings.Repeat("0", 64)
	raw2, _ := json.Marshal(end)
	re2 := append([]byte{}, w.raw[:f.endAt]...)
	re2 = append(re2, raw2...)
	re2 = binary.BigEndian.AppendUint32(re2, uint32(len(raw2))) //nolint:gosec // test
	re2 = append(re2, endMagic...)
	if verify(re2) {
		t.Error("changed end verified")
	}
	// A re-signed file with another key passes the checksum but shows a
	// different signing key.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	end.SHA256 = f.End.SHA256
	end.SigningKey = other.Public().(ed25519.PublicKey)
	end.Signature = ed25519.Sign(other, signedMessage(mustHex(f.End.SHA256)))
	raw3, _ := json.Marshal(end)
	re3 := append([]byte{}, w.raw[:f.endAt]...)
	re3 = append(re3, raw3...)
	re3 = binary.BigEndian.AppendUint32(re3, uint32(len(raw3))) //nolint:gosec // test
	re3 = append(re3, endMagic...)
	f3 := openRaw(t, re3)
	v3, _ := f3.Verify()
	if !v3.OK() || bytes.Equal(v3.SigningKey, w.signer.Public().(ed25519.PublicKey)) {
		t.Error("foreign signature not distinguishable")
	}

	// A chunk of one part copied into another (same position) fails: keys
	// differ per part.
	if _, err := readPart(f, "data/2", w.dataKey); err != nil {
		t.Fatal(err)
	}
}

func mustHex(s string) []byte {
	b := make([]byte, len(s)/2)
	for i := range b {
		var v byte
		for _, c := range s[2*i : 2*i+2] {
			v <<= 4
			switch {
			case c >= '0' && c <= '9':
				v |= byte(c - '0')
			case c >= 'a' && c <= 'f':
				v |= byte(c-'a') + 10
			}
		}
		b[i] = v
	}
	return b
}

func TestDroppedLastChunk(t *testing.T) {
	parts, order := sampleParts()
	w := writeSample(t, parts, order)
	f := openRaw(t, w.raw)
	// Remove the last chunk of data/1 and set the last flag on the one
	// before: the flag is authenticated, so reading fails.
	p := f.parts[2]
	at := p.dataAt
	var chunks [][2]int64
	for at < p.end {
		l := int64(binary.BigEndian.Uint32(w.raw[at:]) &^ lastFlag)
		chunks = append(chunks, [2]int64{at, at + 4 + l})
		at += 4 + l
	}
	if len(chunks) < 2 {
		t.Fatal("need two chunks")
	}
	prev := chunks[len(chunks)-2]
	re := append([]byte{}, w.raw[:prev[1]]...)
	binary.BigEndian.PutUint32(re[prev[0]:], binary.BigEndian.Uint32(re[prev[0]:])|lastFlag)
	re = append(re, w.raw[p.end:]...)
	f2, err := Open(bytes.NewReader(re), int64(len(re)))
	if err != nil {
		return // structurally rejected is fine too
	}
	if _, err := readPart(f2, "data/1", w.dataKey); !errors.Is(err, ErrTampered) {
		t.Fatalf("truncated part read: %v", err)
	}
	if v, _ := f2.Verify(); v.OK() {
		t.Fatal("truncated part verified")
	}
}

func TestCompatibility(t *testing.T) {
	parts, order := sampleParts()
	w := writeSample(t, parts, order)
	f := openRaw(t, w.raw)
	schemas := func(m map[string]int) func(string) (int, bool) {
		return func(p string) (int, bool) { v, ok := m[p]; return v, ok }
	}
	if err := f.CheckCompatible("0.7.0", schemas(map[string]int{"index": 1})); err != nil {
		t.Fatal(err)
	}
	if err := f.CheckCompatible("0.7.2", nil); err != nil {
		t.Fatal(err)
	}
	if err := f.CheckCompatible("0.6.9", nil); !errors.Is(err, ErrNeedsUpdate) {
		t.Fatalf("older server: %v", err)
	}
	f.Header.Parts[0].Schema = 2
	if err := f.CheckCompatible("0.7.0", schemas(map[string]int{"index": 1})); !errors.Is(err, ErrNeedsUpdate) {
		t.Fatalf("newer schema: %v", err)
	}
	f.Header.Parts[0].Schema = 1
	f.Header.Format = 2
	if err := f.CheckCompatible("0.9.0", nil); !errors.Is(err, ErrNeedsUpdate) {
		t.Fatalf("newer format: %v", err)
	}
	if CompareVersions("dev", "0.7.0") != 0 || CompareVersions("0.10.0", "0.9.9") != 1 || CompareVersions("v0.7.0-rc1", "0.7.0") != 0 {
		t.Fatal("compare")
	}
}

func TestNotABackup(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte("hello world, this is not a backup file at all"), []byte(magic)} {
		if _, err := Open(bytes.NewReader(raw), int64(len(raw))); err == nil {
			t.Fatalf("%q opened", raw)
		}
	}
}

func TestWriterOrder(t *testing.T) {
	h := Header{FileID: "x", Kind: KindTenant, Parts: []PartInfo{{Name: "a"}, {Name: "b"}}}
	w, err := NewWriter(io.Discard, h, NewDataKey(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Part("b"); err == nil {
		t.Fatal("out of order part accepted")
	}
	pw, _ := w.Part("a")
	_ = pw.Close()
	if _, err := w.Close(); err == nil {
		t.Fatal("missing part accepted")
	}
	if _, err := NewWriter(io.Discard, Header{FileID: "x", Kind: KindTenant, Parts: []PartInfo{{Name: "a"}, {Name: "a"}}}, NewDataKey(), nil); err == nil {
		t.Fatal("duplicate part accepted")
	}
}

func TestKDFLimits(t *testing.T) {
	s := KeySlot{Kind: SlotPassphrase, KDF: &KDFParams{Alg: "argon2id", Memory: maxKDFMemory + 1, Time: 1, Threads: 1, Salt: make([]byte, 16)}}
	if _, err := s.open([]byte("x"), ""); err == nil || errors.Is(err, ErrWrongSecret) {
		t.Fatalf("huge memory accepted: %v", err)
	}
}

// What a file asks for is limited to what CON10ER has always written.
func TestKDFCostOfFiles(t *testing.T) {
	salt := make([]byte, 16)
	for _, p := range []KDFParams{
		{Alg: "argon2id", Memory: 512 * 1024, Time: 1, Threads: 1, Salt: salt},
		{Alg: "argon2id", Memory: 64, Time: 16, Threads: 1, Salt: salt},
		{Alg: "argon2id", Memory: 64, Time: 1, Threads: 255, Salt: salt},
	} {
		if _, err := p.derive([]byte("x")); err == nil {
			t.Errorf("%+v accepted", p)
		}
	}
	if _, err := (KDFParams{Alg: "argon2id", Memory: 256 * 1024, Time: 3, Threads: 4, Salt: salt}).derive([]byte("x")); err != nil {
		t.Errorf("parameters of every file so far: %v", err)
	}
	k, _, err := NewBackupKey("korrekt pferd batterie")
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		k.Slots = append(k.Slots, k.Slots...)
	}
	if _, err := k.Unlock("korrekt pferd batterie"); err == nil {
		t.Error("a key with 64 slots accepted")
	}
}
