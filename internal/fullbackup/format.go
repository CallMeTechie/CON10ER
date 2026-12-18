package fullbackup

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"strconv"
	"strings"
	"time"
)

// FormatVersion is the version of the file layout this package writes.
// Readers accept every version up to it.
const FormatVersion = 1

// Extension of backup files.
const Extension = ".c10backup"

// Layout:
//
//	"C10BACKUP\n"  uint32 len(head)  head (JSON)
//	per part:  'P'  uint16 len(name) name  chunks...
//	           chunk: uint32 (len | lastFlag) ciphertext (AES-256-GCM, tag included)
//	'E'
//	end (JSON)  uint32 len(end)  "C10END\n"
//
// The end holds the SHA-256 of each part record and of every byte before
// the end, and the Ed25519 signature over that hash.
const (
	magic     = "C10BACKUP\n"
	endMagic  = "C10END\n"
	recPart   = 'P'
	recEnd    = 'E'
	lastFlag  = uint32(1) << 31
	ChunkSize = 4 << 20

	maxHead    = 4 << 20
	maxEnd     = 4 << 20
	maxNameLen = 256
)

// File kinds.
const (
	KindTenant  = "tenant"
	KindServer  = "server"
	KindPartial = "partial"
)

// PartInfo names a part and the schema version of its content.
type PartInfo struct {
	Name   string `json:"name"`
	Schema int    `json:"schema"`
}

// Header is the readable head of a file. It must not name tenants,
// stacks, users or domains.
type Header struct {
	Format    int        `json:"format"`
	FileID    string     `json:"fileId"`
	Con10er   string     `json:"con10er"`
	CreatedAt time.Time  `json:"createdAt"`
	Kind      string     `json:"kind"`
	Trigger   string     `json:"trigger"`
	Data      bool       `json:"data"`
	Parts     []PartInfo `json:"parts"`
	Wrap      Wrap       `json:"wrap"`
	Hint      string     `json:"hint,omitempty"`
	DBSchema  int64      `json:"dbSchema,omitempty"`
}

// PartSum is the checksum of one part record in the end.
type PartSum struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// End is the readable end of a file.
type End struct {
	Parts      []PartSum `json:"parts"`
	SHA256     string    `json:"sha256"`
	SigningKey []byte    `json:"signingKey,omitempty"`
	Signature  []byte    `json:"signature,omitempty"`
}

// Errors of reading.
var (
	ErrNotBackup = errors.New("keine .c10backup-Datei")
	ErrTampered  = errors.New("die Datei ist beschädigt oder wurde verändert")
)

// Writer streams a file.
type Writer struct {
	w       io.Writer
	sum     hash.Hash
	head    Header
	headSum [32]byte
	dataKey []byte
	signer  ed25519.PrivateKey
	next    int
	open    *partWriter
	sums    []PartSum
	err     error
}

// NewWriter writes the head. dataKey encrypts the parts (its wrapping is
// in h.Wrap); signer, if set, signs the file.
func NewWriter(w io.Writer, h Header, dataKey []byte, signer ed25519.PrivateKey) (*Writer, error) {
	if len(dataKey) != 32 {
		return nil, errors.New("data key must be 32 bytes")
	}
	h.Format = FormatVersion
	if h.FileID == "" || h.Kind == "" {
		return nil, errors.New("file id and kind are required")
	}
	seen := map[string]bool{}
	for _, p := range h.Parts {
		if p.Name == "" || len(p.Name) > maxNameLen || seen[p.Name] {
			return nil, fmt.Errorf("invalid part name %q", p.Name)
		}
		seen[p.Name] = true
	}
	head, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	wr := &Writer{w: w, sum: sha256.New(), head: h, headSum: sha256.Sum256(head), dataKey: dataKey, signer: signer}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(head))) //nolint:gosec // bounded below
	if len(head) > maxHead {
		return nil, errors.New("head too large")
	}
	if err := wr.write([]byte(magic), n[:], head); err != nil {
		return nil, err
	}
	return wr, nil
}

func (w *Writer) write(parts ...[]byte) error {
	if w.err != nil {
		return w.err
	}
	for _, p := range parts {
		w.sum.Write(p)
		if w.open != nil {
			w.open.sum.Write(p)
			w.open.size += int64(len(p))
		}
		if _, err := w.w.Write(p); err != nil {
			w.err = err
			return err
		}
	}
	return nil
}

// Part starts the next part, which must be the next one in the head. The
// returned writer must be closed before the next part.
func (w *Writer) Part(name string) (io.WriteCloser, error) {
	if w.open != nil {
		return nil, errors.New("previous part not closed")
	}
	if w.next >= len(w.head.Parts) || w.head.Parts[w.next].Name != name {
		return nil, fmt.Errorf("part %q is not next in the head", name)
	}
	aead, err := partAEAD(w.dataKey, w.head.FileID, w.next, name)
	if err != nil {
		return nil, err
	}
	pw := &partWriter{w: w, aead: aead, index: w.next, name: name, sum: sha256.New(), buf: make([]byte, 0, ChunkSize)}
	w.open = pw
	var n [2]byte
	binary.BigEndian.PutUint16(n[:], uint16(len(name))) //nolint:gosec // checked in NewWriter
	if err := w.write([]byte{recPart}, n[:], []byte(name)); err != nil {
		return nil, err
	}
	w.next++
	return pw, nil
}

// Close writes the end. Every part of the head must have been written.
func (w *Writer) Close() (End, error) {
	if w.open != nil {
		return End{}, errors.New("part not closed")
	}
	if w.next != len(w.head.Parts) {
		return End{}, fmt.Errorf("only %d of %d parts written", w.next, len(w.head.Parts))
	}
	if err := w.write([]byte{recEnd}); err != nil {
		return End{}, err
	}
	total := w.sum.Sum(nil)
	end := End{Parts: w.sums, SHA256: hex.EncodeToString(total)}
	if w.signer != nil {
		end.SigningKey = w.signer.Public().(ed25519.PublicKey)
		end.Signature = ed25519.Sign(w.signer, signedMessage(total))
	}
	raw, err := json.Marshal(end)
	if err != nil {
		return End{}, err
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(raw))) //nolint:gosec // small
	if _, err := w.w.Write(append(append(raw, n[:]...), endMagic...)); err != nil {
		return End{}, err
	}
	return end, nil
}

func signedMessage(sum []byte) []byte {
	return append([]byte("c10backup/v1/signature\x00"), sum...)
}

func partAEAD(dataKey []byte, fileID string, index int, name string) (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, dataKey, []byte(fileID), "c10backup/v1/part/"+strconv.Itoa(index)+"/"+name, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func chunkNonce(i uint64) []byte {
	n := make([]byte, 12)
	binary.BigEndian.PutUint64(n[4:], i)
	return n
}

func chunkAAD(headSum [32]byte, part int, chunk uint64, last bool) []byte {
	b := make([]byte, 0, 32+4+8+1)
	b = append(b, headSum[:]...)
	b = binary.BigEndian.AppendUint32(b, uint32(part)) //nolint:gosec // small
	b = binary.BigEndian.AppendUint64(b, chunk)
	if last {
		return append(b, 1)
	}
	return append(b, 0)
}

type partWriter struct {
	w      *Writer
	aead   cipher.AEAD
	index  int
	name   string
	chunk  uint64
	buf    []byte
	sum    hash.Hash
	size   int64
	closed bool
}

func (p *partWriter) Write(b []byte) (int, error) {
	if p.closed {
		return 0, errors.New("part closed")
	}
	n := 0
	for len(b) > 0 {
		room := ChunkSize - len(p.buf)
		take := min(room, len(b))
		p.buf = append(p.buf, b[:take]...)
		b, n = b[take:], n+take
		if len(p.buf) == ChunkSize && len(b) > 0 {
			if err := p.flush(false); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

func (p *partWriter) flush(last bool) error {
	ct := p.aead.Seal(nil, chunkNonce(p.chunk), p.buf, chunkAAD(p.w.headSum, p.index, p.chunk, last))
	l := uint32(len(ct)) //nolint:gosec // at most ChunkSize+16
	if last {
		l |= lastFlag
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], l)
	if err := p.w.write(n[:], ct); err != nil {
		return err
	}
	p.chunk++
	p.buf = p.buf[:0]
	return nil
}

// Close writes the last chunk (possibly empty) of the part.
func (p *partWriter) Close() error {
	if p.closed {
		return nil
	}
	// A full buffer that was not flushed is the last chunk.
	if err := p.flush(true); err != nil {
		return err
	}
	p.closed = true
	p.w.sums = append(p.w.sums, PartSum{Name: p.name, Size: p.size, SHA256: hex.EncodeToString(p.sum.Sum(nil))})
	p.w.open = nil
	return nil
}

// File is an opened backup file.
type File struct {
	r       io.ReaderAt
	size    int64
	Header  Header
	End     End
	headRaw []byte
	headSum [32]byte
	// parts are the offsets of the part records (after the name).
	parts []partRec
	endAt int64
}

type partRec struct {
	name     string
	start    int64 // first byte of the record ('P')
	dataAt   int64 // first chunk
	end      int64 // byte after the last chunk
	complete bool
}

// Open reads the head and the end and finds the parts. It does not check
// checksums (Verify) and needs no key.
func Open(r io.ReaderAt, size int64) (*File, error) {
	f := &File{r: r, size: size}
	if size < int64(len(magic)+4+1+4+len(endMagic)) {
		return nil, ErrNotBackup
	}
	pre := make([]byte, len(magic)+4)
	if _, err := r.ReadAt(pre, 0); err != nil {
		return nil, ErrNotBackup
	}
	if string(pre[:len(magic)]) != magic {
		return nil, ErrNotBackup
	}
	hl := int64(binary.BigEndian.Uint32(pre[len(magic):]))
	if hl <= 0 || hl > maxHead || int64(len(pre))+hl > size {
		return nil, ErrTampered
	}
	f.headRaw = make([]byte, hl)
	if _, err := r.ReadAt(f.headRaw, int64(len(pre))); err != nil {
		return nil, ErrTampered
	}
	f.headSum = sha256.Sum256(f.headRaw)
	if err := json.Unmarshal(f.headRaw, &f.Header); err != nil {
		return nil, fmt.Errorf("%w: Kopf unlesbar", ErrTampered)
	}
	// End.
	tail := make([]byte, 4+len(endMagic))
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil {
		return nil, ErrTampered
	}
	if string(tail[4:]) != endMagic {
		return nil, fmt.Errorf("%w: das Ende fehlt (abgeschnitten?)", ErrTampered)
	}
	el := int64(binary.BigEndian.Uint32(tail[:4]))
	f.endAt = size - int64(len(tail)) - el
	if el <= 0 || el > maxEnd || f.endAt < int64(len(pre))+hl {
		return nil, ErrTampered
	}
	endRaw := make([]byte, el)
	if _, err := r.ReadAt(endRaw, f.endAt); err != nil {
		return nil, ErrTampered
	}
	if err := json.Unmarshal(endRaw, &f.End); err != nil {
		return nil, fmt.Errorf("%w: Ende unlesbar", ErrTampered)
	}
	if err := f.scan(int64(len(pre)) + hl); err != nil {
		return nil, err
	}
	return f, nil
}

// scan walks the records between head and end.
func (f *File) scan(at int64) error {
	var b [4]byte
	for {
		if at >= f.endAt {
			return fmt.Errorf("%w: Abschluss-Markierung fehlt", ErrTampered)
		}
		if _, err := f.r.ReadAt(b[:1], at); err != nil {
			return ErrTampered
		}
		switch b[0] {
		case recEnd:
			if at+1 != f.endAt {
				return fmt.Errorf("%w: Daten nach dem Abschluss", ErrTampered)
			}
			return nil
		case recPart:
		default:
			return fmt.Errorf("%w: unbekannter Abschnitt", ErrTampered)
		}
		rec := partRec{start: at}
		if _, err := f.r.ReadAt(b[:2], at+1); err != nil {
			return ErrTampered
		}
		nl := int64(binary.BigEndian.Uint16(b[:2]))
		if nl == 0 || nl > maxNameLen || at+3+nl > f.endAt {
			return ErrTampered
		}
		name := make([]byte, nl)
		if _, err := f.r.ReadAt(name, at+3); err != nil {
			return ErrTampered
		}
		rec.name = string(name)
		at += 3 + nl
		rec.dataAt = at
		for {
			if at+4 > f.endAt {
				return fmt.Errorf("%w: Teil %q abgeschnitten", ErrTampered, rec.name)
			}
			if _, err := f.r.ReadAt(b[:4], at); err != nil {
				return ErrTampered
			}
			l := binary.BigEndian.Uint32(b[:4])
			cl := int64(l &^ lastFlag)
			if cl < 16 || cl > ChunkSize+16 || at+4+cl > f.endAt {
				return fmt.Errorf("%w: Teil %q abgeschnitten", ErrTampered, rec.name)
			}
			at += 4 + cl
			if l&lastFlag != 0 {
				rec.complete = true
				break
			}
		}
		rec.end = at
		f.parts = append(f.parts, rec)
	}
}

// Size is the file size in bytes.
func (f *File) Size() int64 { return f.size }

// HeadRaw returns the head as stored.
func (f *File) HeadRaw() []byte { return bytes.Clone(f.headRaw) }

// Verification is the result of Verify (without key).
type Verification struct {
	// ChecksumOK: the SHA-256 over the file matches the end.
	ChecksumOK bool
	// SignatureOK: the signature over the checksum is valid for SigningKey.
	SignatureOK bool
	Signed      bool
	SigningKey  ed25519.PublicKey
	// Complete: every part of the head is present once, in order, with its
	// last chunk, and its checksum matches.
	Complete bool
	Problems []string
	SHA256   string
}

// OK reports whether the file passed every check.
func (v Verification) OK() bool { return v.ChecksumOK && v.Complete && (!v.Signed || v.SignatureOK) }

// Verify checks checksums, signature and completeness. It reads the
// whole file.
func (f *File) Verify() (Verification, error) {
	v := Verification{SHA256: f.End.SHA256}
	all := sha256.New()
	if _, err := io.Copy(all, io.NewSectionReader(f.r, 0, f.endAt)); err != nil {
		return v, err
	}
	sum := all.Sum(nil)
	v.ChecksumOK = hex.EncodeToString(sum) == f.End.SHA256
	if !v.ChecksumOK {
		v.Problems = append(v.Problems, "Prüfsumme der Datei stimmt nicht")
	}
	if len(f.End.Signature) > 0 {
		v.Signed = true
		if len(f.End.SigningKey) == ed25519.PublicKeySize {
			v.SigningKey = ed25519.PublicKey(f.End.SigningKey)
			v.SignatureOK = ed25519.Verify(v.SigningKey, signedMessage(sum), f.End.Signature)
		}
		if !v.SignatureOK {
			v.Problems = append(v.Problems, "Signatur ungültig")
		}
	}
	v.Complete = true
	if len(f.parts) != len(f.Header.Parts) || len(f.End.Parts) != len(f.Header.Parts) {
		v.Complete = false
		v.Problems = append(v.Problems, fmt.Sprintf("%d von %d Teilen vorhanden", len(f.parts), len(f.Header.Parts)))
	}
	for i, p := range f.parts {
		if i >= len(f.Header.Parts) || p.name != f.Header.Parts[i].Name || !p.complete {
			v.Complete = false
			v.Problems = append(v.Problems, fmt.Sprintf("Teil %d (%s) fehlt oder steht an falscher Stelle", i+1, p.name))
			continue
		}
		h := sha256.New()
		if _, err := io.Copy(h, io.NewSectionReader(f.r, p.start, p.end-p.start)); err != nil {
			return v, err
		}
		if i >= len(f.End.Parts) || f.End.Parts[i].Name != p.name || f.End.Parts[i].SHA256 != hex.EncodeToString(h.Sum(nil)) ||
			f.End.Parts[i].Size != p.end-p.start {
			v.Complete = false
			v.Problems = append(v.Problems, fmt.Sprintf("Prüfsumme von Teil %d (%s) stimmt nicht", i+1, p.name))
		}
	}
	return v, nil
}

// HasPart reports whether the head lists the part.
func (f *File) HasPart(name string) bool {
	for _, p := range f.Header.Parts {
		if p.Name == name {
			return true
		}
	}
	return false
}

// PartSchema returns the schema version of a part (0 if missing).
func (f *File) PartSchema(name string) int {
	for _, p := range f.Header.Parts {
		if p.Name == name {
			return p.Schema
		}
	}
	return 0
}

// Part returns a reader of the decrypted content of a part. Any change of
// the file makes Read fail with ErrTampered at the latest at the end of
// the part.
func (f *File) Part(name string, dataKey []byte) (io.Reader, error) {
	for i, p := range f.parts {
		if p.name != name {
			continue
		}
		if i >= len(f.Header.Parts) || f.Header.Parts[i].Name != name {
			return nil, ErrTampered
		}
		aead, err := partAEAD(dataKey, f.Header.FileID, i, name)
		if err != nil {
			return nil, err
		}
		return &partReader{f: f, aead: aead, index: i, r: bufio.NewReaderSize(io.NewSectionReader(f.r, p.dataAt, p.end-p.dataAt), 64<<10)}, nil
	}
	return nil, fmt.Errorf("teil %q fehlt", name)
}

// CheckDataKey decrypts the first chunk of the first part: a wrong key
// fails here without reading the whole file.
func (f *File) CheckDataKey(dataKey []byte) error {
	if len(f.parts) == 0 {
		return nil
	}
	r, err := f.Part(f.parts[0].name, dataKey)
	if err != nil {
		return err
	}
	pr := r.(*partReader)
	if err := pr.fill(); err != nil {
		if errors.Is(err, ErrTampered) {
			return ErrWrongSecret
		}
		return err
	}
	return nil
}

type partReader struct {
	f     *File
	aead  cipher.AEAD
	index int
	r     *bufio.Reader
	chunk uint64
	buf   []byte
	done  bool
}

func (p *partReader) fill() error {
	var n [4]byte
	if _, err := io.ReadFull(p.r, n[:]); err != nil {
		return ErrTampered
	}
	l := binary.BigEndian.Uint32(n[:])
	last := l&lastFlag != 0
	ct := make([]byte, l&^lastFlag)
	if _, err := io.ReadFull(p.r, ct); err != nil {
		return ErrTampered
	}
	plain, err := p.aead.Open(ct[:0], chunkNonce(p.chunk), ct, chunkAAD(p.f.headSum, p.index, p.chunk, last))
	if err != nil {
		return ErrTampered
	}
	p.chunk++
	p.buf = plain
	p.done = last
	return nil
}

func (p *partReader) Read(b []byte) (int, error) {
	for len(p.buf) == 0 {
		if p.done {
			return 0, io.EOF
		}
		if err := p.fill(); err != nil {
			return 0, err
		}
	}
	n := copy(b, p.buf)
	p.buf = p.buf[n:]
	return n, nil
}

// ErrNeedsUpdate means the file was written by a newer CON10ER.
var ErrNeedsUpdate = errors.New("die Datei stammt aus einer neueren CON10ER-Version. Bitte zuerst CON10ER aktualisieren")

// CheckCompatible refuses files of a newer format, CON10ER version or
// part schema than supported. schemaOf returns the newest schema version
// this server reads for a part (false: unknown part, ignored).
func (f *File) CheckCompatible(serverVersion string, schemaOf func(part string) (int, bool)) error {
	if f.Header.Format > FormatVersion || f.Header.Format < 1 {
		return ErrNeedsUpdate
	}
	if CompareVersions(f.Header.Con10er, serverVersion) > 0 {
		return ErrNeedsUpdate
	}
	if schemaOf == nil {
		return nil
	}
	for _, p := range f.Header.Parts {
		if limit, ok := schemaOf(p.Name); ok && p.Schema > limit {
			return ErrNeedsUpdate
		}
	}
	return nil
}

// CompareVersions compares two versions "a.b.c[-x]"; unparsable versions
// (development builds) compare equal.
func CompareVersions(a, b string) int {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	if !oka || !okb {
		return 0
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseVersion(s string) ([3]int, bool) {
	var out [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	f := strings.Split(s, ".")
	if len(f) != 3 {
		return out, false
	}
	for i, x := range f {
		n, err := strconv.Atoi(x)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
