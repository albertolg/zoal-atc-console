package navdata

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"
)

// ParserVersion changes whenever this package reads a source file differently.
//
// It is part of the dataset identity on purpose. A fixed parser produces a
// different dataset from the same bytes, and a console that reused the old one
// because the files had not changed would be running a bug it had already
// fixed.
const ParserVersion = "navdata-parser-v36"

// SchemaVersion changes whenever a stored chunk's shape changes. A reader that
// does not know the schema refuses the dataset rather than decoding it wrongly.
const SchemaVersion uint16 = 2

// Fingerprint is one source file identified by its content.
type Fingerprint struct {
	Kind   Kind   `json:"kind"`
	Origin Origin `json:"origin"`
	Label  string `json:"label"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest is the complete description of one dataset: what it was built from,
// what built it, and what it contains.
type Manifest struct {
	DatasetID     string        `json:"dataset_id"`
	Root          string        `json:"root"`
	Cycle         Cycle         `json:"cycle"`
	ParserVersion string        `json:"parser_version"`
	SchemaVersion uint16        `json:"schema_version"`
	BuiltAt       time.Time     `json:"built_at"`
	BuildDuration time.Duration `json:"build_duration"`
	Sources       []Fingerprint `json:"sources"`
	// Chunks is what a reader can ask for, by kind and key.
	Chunks []ChunkRef `json:"chunks,omitempty"`
	// Counts are for operators: how much of each thing the dataset holds.
	Counts map[string]int `json:"counts,omitempty"`
}

// ChunkRef is one immutable stored chunk.
type ChunkRef struct {
	Kind Kind   `json:"kind"`
	Key  string `json:"key"`
	// SHA256 is of the encoded bytes, so a reader can prove what it loaded is
	// what the builder wrote.
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// Fingerprints hashes every source file.
//
// The whole content is hashed rather than size and modification time, because
// the question the dataset ID answers is "is this the same data", and a file
// restored from a backup or synced from another machine answers that wrongly by
// timestamp. Hashing 600 MB takes about a second and happens once per build.
func Fingerprints(sources []Source) ([]Fingerprint, error) {
	out := make([]Fingerprint, len(sources))
	workers := min(runtime.NumCPU(), 8)
	var wait sync.WaitGroup
	var lock sync.Mutex
	var failure error
	queue := make(chan int)

	for range workers {
		wait.Go(func() {
			for i := range queue {
				sum, err := hashFile(sources[i].Path)
				if err != nil {
					lock.Lock()
					if failure == nil {
						failure = err
					}
					lock.Unlock()
					continue
				}
				out[i] = Fingerprint{
					Kind: sources[i].Kind, Origin: sources[i].Origin,
					Label: sources[i].Label, Path: sources[i].Path,
					Size: sources[i].Size, SHA256: sum,
				}
			}
		})
	}
	for i := range sources {
		queue <- i
	}
	close(queue)
	wait.Wait()
	if failure != nil {
		return nil, failure
	}
	return out, nil
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("navdata: read %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", fmt.Errorf("navdata: hash %s: %w", path, err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// DatasetID is the identity of a dataset: the same sources, cycle, parser and
// schema always produce the same one, and any change to any of them produces a
// different one.
//
// Sources are hashed in a sorted order rather than the order they were found,
// so two consoles that walked one installation's directories differently still
// agree on what they are looking at.
func DatasetID(cycle Cycle, sources []Fingerprint) string {
	ordered := append([]Fingerprint(nil), sources...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Kind != ordered[j].Kind {
			return ordered[i].Kind < ordered[j].Kind
		}
		if ordered[i].Label != ordered[j].Label {
			return ordered[i].Label < ordered[j].Label
		}
		return ordered[i].SHA256 < ordered[j].SHA256
	})

	digest := sha256.New()
	write := func(parts ...string) {
		for _, part := range parts {
			// Length-prefixed, so no combination of field values can be
			// rearranged into the same byte stream as a different dataset.
			_, _ = fmt.Fprintf(digest, "%d:%s\n", len(part), part)
		}
	}
	write("schema", fmt.Sprint(SchemaVersion))
	write("parser", ParserVersion)
	write("cycle", cycle.AIRAC, cycle.Revision)
	for _, source := range ordered {
		write(string(source.Kind), string(source.Origin), source.Label, source.SHA256)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// Validate refuses a manifest a reader cannot trust.
func (m *Manifest) Validate() error {
	if len(m.DatasetID) != 64 {
		return fmt.Errorf("navdata: manifest dataset id is invalid")
	}
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("navdata: dataset schema %d, this console reads %d", m.SchemaVersion, SchemaVersion)
	}
	if m.ParserVersion != ParserVersion {
		return fmt.Errorf("navdata: dataset parser %q, this console runs %q", m.ParserVersion, ParserVersion)
	}
	if len(m.Sources) == 0 {
		return fmt.Errorf("navdata: manifest names no sources")
	}
	if want := DatasetID(m.Cycle, m.Sources); want != m.DatasetID {
		// The manifest describes a different build from the one it claims to
		// be. Nothing downstream can be trusted after that.
		return fmt.Errorf("navdata: manifest dataset id does not match its own sources")
	}
	return nil
}

// Chunk finds a stored chunk reference.
func (m *Manifest) Chunk(kind Kind, key string) (ChunkRef, bool) {
	for _, ref := range m.Chunks {
		if ref.Kind == kind && ref.Key == key {
			return ref, true
		}
	}
	return ChunkRef{}, false
}
