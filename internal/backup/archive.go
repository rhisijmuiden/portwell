package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/klauspost/compress/zstd"
)

// FormatVersion is the on-target layout version.
const FormatVersion = 1

// A backup set is a folder on the target:
//
//	<set>/info.json                 plain metadata, written last (marks the set complete)
//	<set>/manifest.json.zst[.age]   every file in the backup and the set holding its data
//	<set>/data-00000[.age] ...      tar stream, zstd-compressed, optionally age-encrypted,
//	                                split into parts of at most PartSize bytes
const (
	infoName     = "info.json"
	manifestName = "manifest.json.zst"
	dataPrefix   = "data-"
	ageSuffix    = ".age"
)

// PartSize is the largest data part uploaded in one transfer.
var PartSize int64 = 256 << 20

// SourceInfo describes something that was backed up.
type SourceInfo struct {
	Type string `json:"type"` // system | storage
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}

// Info is the plain-text description of a set.
type Info struct {
	Format    int          `json:"format"`
	ID        string       `json:"id"`
	Kind      string       `json:"kind"` // full | incremental
	Base      string       `json:"base"` // the full set this chain starts with
	Parent    string       `json:"parent,omitempty"`
	JobID     string       `json:"jobId"`
	JobName   string       `json:"jobName"`
	CreatedAt time.Time    `json:"createdAt"`
	Version   string       `json:"version"`
	Database  string       `json:"database"`
	Encrypted bool         `json:"encrypted"`
	Parts     int          `json:"parts"`
	Files     int64        `json:"files"`      // files whose data is in this set
	Bytes     int64        `json:"bytes"`      // uncompressed size of those files
	Stored    int64        `json:"stored"`     // bytes on the target
	Total     int64        `json:"totalFiles"` // files in the backup (this set and its parents)
	Sources   []SourceInfo `json:"sources"`
}

// ManifestEntry is one file or folder.
type ManifestEntry struct {
	Source string `json:"s"` // "system" or a storage backend id
	Path   string `json:"p"`
	Dir    bool   `json:"d,omitempty"`
	Size   int64  `json:"z,omitempty"`
	MTime  int64  `json:"m,omitempty"` // unix seconds
	In     string `json:"i,omitempty"` // set holding the data
}

// Manifest lists the complete state at the time of a set.
type Manifest struct {
	Set     string          `json:"set"`
	Entries []ManifestEntry `json:"entries"`
}

func (e ManifestEntry) key() string { return e.Source + "\x00" + e.Path }

// tarName is the name of an entry inside the data stream.
func tarName(source, p string) string {
	return source + "/" + strings.TrimPrefix(p, "/")
}

func newSetID(kind string, t time.Time) string {
	return t.UTC().Format("20060102T150405Z") + "-" + kind
}

// ---------------------------------------------------------------- encryption

// ScryptWorkFactor overrides age's scrypt work factor (log2 N) for new
// encrypted backups. Zero keeps age's default (18, about one second per
// file). Tests lower it, because the race detector makes scrypt very slow.
var ScryptWorkFactor int

func encrypter(w io.Writer, passphrase string) (io.WriteCloser, error) {
	if passphrase == "" {
		return nopWriteCloser{w}, nil
	}
	r, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, err
	}
	if ScryptWorkFactor > 0 {
		r.SetWorkFactor(ScryptWorkFactor)
	}
	return age.Encrypt(w, r)
}

func decrypter(r io.Reader, passphrase string, encrypted bool) (io.Reader, error) {
	if !encrypted {
		return r, nil
	}
	if passphrase == "" {
		return nil, errors.New("this backup is encrypted: enter its passphrase")
	}
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, err
	}
	out, err := age.Decrypt(r, id)
	if err != nil {
		return nil, fmt.Errorf("decrypt: wrong passphrase or damaged backup (%v)", err)
	}
	return out, nil
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// ---------------------------------------------------------------- part writer

// partWriter spools the data stream to a temporary file and uploads it in
// parts of PartSize, so targets that need the size up front (SCP) work and
// a failed transfer only repeats one part.
type partWriter struct {
	ctx    context.Context
	t      Target
	dir    string
	tmpDir string
	suffix string
	n      int
	f      *os.File
	size   int64
	stored int64
}

func (p *partWriter) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		if p.f == nil {
			f, err := os.CreateTemp(p.tmpDir, "part-*")
			if err != nil {
				return written, err
			}
			p.f, p.size = f, 0
		}
		room := PartSize - p.size
		chunk := b
		if int64(len(chunk)) > room {
			chunk = b[:room]
		}
		n, err := p.f.Write(chunk)
		written += n
		p.size += int64(n)
		if err != nil {
			return written, err
		}
		b = b[n:]
		if p.size >= PartSize {
			if err := p.flush(); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (p *partWriter) flush() error {
	if p.f == nil {
		return nil
	}
	f := p.f
	p.f = nil
	defer func() { f.Close(); os.Remove(f.Name()) }()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	name := fmt.Sprintf("%s/%s%05d%s", p.dir, dataPrefix, p.n, p.suffix)
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err = p.t.Put(p.ctx, name, f, p.size); err == nil {
			break
		}
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		time.Sleep(time.Duration(attempt+1) * 3 * time.Second)
	}
	if err != nil {
		return err
	}
	p.n++
	p.stored += p.size
	return nil
}

// Close uploads the last part (an empty stream still gets one part).
func (p *partWriter) Close() error {
	if p.f == nil && p.n == 0 {
		f, err := os.CreateTemp(p.tmpDir, "part-*")
		if err != nil {
			return err
		}
		p.f, p.size = f, 0
	}
	return p.flush()
}

// ---------------------------------------------------------------- part reader

// partReader reads data-00000, data-00001, ... in order.
type partReader struct {
	ctx    context.Context
	t      Target
	dir    string
	suffix string
	parts  int
	i      int
	cur    io.ReadCloser
}

func (p *partReader) Read(b []byte) (int, error) {
	for {
		if p.cur == nil {
			if p.i >= p.parts {
				return 0, io.EOF
			}
			rc, err := p.t.Get(p.ctx, fmt.Sprintf("%s/%s%05d%s", p.dir, dataPrefix, p.i, p.suffix))
			if err != nil {
				return 0, err
			}
			p.cur = rc
			p.i++
		}
		n, err := p.cur.Read(b)
		if errors.Is(err, io.EOF) {
			p.cur.Close()
			p.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (p *partReader) Close() error {
	if p.cur != nil {
		return p.cur.Close()
	}
	return nil
}

// ---------------------------------------------------------------- manifest / info

func writeManifest(ctx context.Context, t Target, dir, passphrase string, m *Manifest) (int64, error) {
	var buf bytes.Buffer
	enc, err := encrypter(&buf, passphrase)
	if err != nil {
		return 0, err
	}
	zw, err := zstd.NewWriter(enc)
	if err != nil {
		return 0, err
	}
	sort.Slice(m.Entries, func(i, j int) bool { return m.Entries[i].key() < m.Entries[j].key() })
	if err := json.NewEncoder(zw).Encode(m); err != nil {
		return 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}
	if err := enc.Close(); err != nil {
		return 0, err
	}
	name := dir + "/" + manifestName
	if passphrase != "" {
		name += ageSuffix
	}
	size := int64(buf.Len())
	return size, t.Put(ctx, name, &buf, size)
}

func readManifest(ctx context.Context, t Target, info *Info, passphrase string) (*Manifest, error) {
	name := info.ID + "/" + manifestName
	if info.Encrypted {
		name += ageSuffix
	}
	rc, err := t.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	r, err := decrypter(rc, passphrase, info.Encrypted)
	if err != nil {
		return nil, err
	}
	zr, err := zstd.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var m Manifest
	if err := json.NewDecoder(zr).Decode(&m); err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	return &m, nil
}

func writeInfo(ctx context.Context, t Target, info *Info) error {
	b, _ := json.MarshalIndent(info, "", "  ")
	return t.Put(ctx, info.ID+"/"+infoName, bytes.NewReader(b), int64(len(b)))
}

func readInfo(ctx context.Context, t Target, set string) (*Info, error) {
	rc, err := t.Get(ctx, set+"/"+infoName)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var info Info
	if err := json.NewDecoder(io.LimitReader(rc, 1<<20)).Decode(&info); err != nil {
		return nil, err
	}
	if info.ID != set {
		return nil, fmt.Errorf("set %s: info names %s", set, info.ID)
	}
	return &info, nil
}

// ListSets returns the complete backup sets on a target, newest first.
// Folders without info.json (an interrupted run) are reported in partial.
func ListSets(ctx context.Context, t Target) (sets []*Info, partial []string, err error) {
	es, err := t.List(ctx, "")
	if err != nil {
		return nil, nil, fmt.Errorf("list backup target: %w", err)
	}
	for _, e := range es {
		if !e.IsDir || !looksLikeSet(e.Name) {
			continue
		}
		info, err := readInfo(ctx, t, e.Name)
		if err != nil {
			partial = append(partial, e.Name)
			continue
		}
		sets = append(sets, info)
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].ID > sets[j].ID })
	return sets, partial, nil
}

func looksLikeSet(name string) bool {
	return len(name) > 17 && name[8] == 'T' && (strings.HasSuffix(name, "-full") || strings.HasSuffix(name, "-incremental"))
}
