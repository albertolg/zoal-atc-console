package exploration

import (
	"bufio"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// spill is where a search keeps what it does not need in memory: a record of
// every state it has found, a summary of every state it has expanded, and the
// states waiting at each depth. A whole flight runs to millions of states and
// each one waiting holds every position's memory; held in memory, the first
// whole arrival filled the machine before it closed.
//
// Memory keeps a state's digest, its parent and its edges, which is what
// deciding whether a state is new and which states can still finish need.
// Everything a report says about a state is read back from here.
type spill struct {
	dir string

	mu      sync.Mutex
	records *os.File
	writer  *bufio.Writer
	offsets []int64
	size    int64

	summaries *os.File
	summary   *bufio.Writer
}

// record is what a report says about one state: how it was reached and where
// the flight was.
type record struct {
	Parent int32  `json:"p"`
	Depth  int32  `json:"d"`
	Place  string `json:"l,omitempty"`
	Tuned  string `json:"t,omitempty"`
	Step   Step   `json:"s"`
}

// stateSummary is what the pilot was offered in a state that was expanded and
// what the console was waiting for, which is a dead end's signature.
type stateSummary struct {
	ID      int32  `json:"i"`
	Place   string `json:"l,omitempty"`
	Tuned   string `json:"t,omitempty"`
	Menu    string `json:"m,omitempty"`
	Pending string `json:"w,omitempty"`
}

// waiting is a state at the edge of the search, as it is written to a level
// file: everything expanding it needs.
type waiting struct {
	ID     int32
	Depth  int32
	Place  string
	Tuned  string
	Turns  uint64
	Clock  time.Time
	Seq    uint64
	Idle   int
	Packed []byte
}

// spillDir is where searches spill: ZOAL_ATC_EXPLORE_DIR, or the system's
// temporary directory.
func spillDir() string {
	if dir := os.Getenv("ZOAL_ATC_EXPLORE_DIR"); dir != "" {
		return dir
	}
	return os.TempDir()
}

func newSpill() (*spill, error) {
	base := spillDir()
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, fmt.Errorf("exploration: spill directory: %w", err)
	}
	dir, err := os.MkdirTemp(base, "explore-*")
	if err != nil {
		return nil, fmt.Errorf("exploration: spill directory: %w", err)
	}
	s := &spill{dir: dir}
	if s.records, err = os.Create(filepath.Join(dir, "records.jsonl")); err != nil {
		return nil, err
	}
	if s.summaries, err = os.Create(filepath.Join(dir, "summaries.jsonl")); err != nil {
		return nil, err
	}
	s.writer = bufio.NewWriterSize(s.records, 1<<20)
	s.summary = bufio.NewWriterSize(s.summaries, 1<<20)
	return s, nil
}

func (s *spill) close() {
	if s == nil {
		return
	}
	_ = s.records.Close()
	_ = s.summaries.Close()
	_ = os.RemoveAll(s.dir)
}

// add writes a state's record and returns its id.
func (s *spill) add(r record) int {
	body, err := json.Marshal(r)
	if err != nil {
		panic(fmt.Sprintf("exploration: encode record: %v", err))
	}
	body = append(body, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	id := len(s.offsets)
	s.offsets = append(s.offsets, s.size)
	if _, err := s.writer.Write(body); err != nil {
		panic(fmt.Sprintf("exploration: write record: %v", err))
	}
	s.size += int64(len(body))
	return id
}

// flush makes every record written so far readable.
func (s *spill) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writer.Flush(); err != nil {
		panic(fmt.Sprintf("exploration: flush records: %v", err))
	}
	if err := s.summary.Flush(); err != nil {
		panic(fmt.Sprintf("exploration: flush summaries: %v", err))
	}
}

func (s *spill) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.offsets)
}

// read is one state's record. Safe to call from any worker once flushed.
func (s *spill) read(id int) record {
	s.mu.Lock()
	start := s.offsets[id]
	end := s.size
	if id+1 < len(s.offsets) {
		end = s.offsets[id+1]
	}
	s.mu.Unlock()
	body := make([]byte, end-start)
	if _, err := s.records.ReadAt(body, start); err != nil && !errors.Is(err, io.EOF) {
		panic(fmt.Sprintf("exploration: read record %d: %v", id, err))
	}
	var r record
	if err := json.Unmarshal(body, &r); err != nil {
		panic(fmt.Sprintf("exploration: decode record %d: %v", id, err))
	}
	return r
}

// trace is the steps from the start of the search to a state.
func (s *spill) trace(id int) []Step {
	var steps []Step
	for id >= 0 {
		r := s.read(id)
		if r.Parent < 0 {
			break
		}
		steps = append(steps, r.Step)
		id = int(r.Parent)
	}
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}
	return steps
}

func (s *spill) summarise(summary stateSummary) {
	body, err := json.Marshal(summary)
	if err != nil {
		panic(fmt.Sprintf("exploration: encode summary: %v", err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.summary.Write(append(body, '\n')); err != nil {
		panic(fmt.Sprintf("exploration: write summary: %v", err))
	}
}

// eachRecord reads every record in order, for a search that stopped short and
// says where its states were.
func (s *spill) eachRecord(visit func(id int, r record)) error {
	s.flush()
	file, err := os.Open(s.records.Name())
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<26)
	for id := 0; scanner.Scan(); id++ {
		var r record
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			return err
		}
		visit(id, r)
	}
	return scanner.Err()
}

func (s *spill) eachSummary(visit func(stateSummary)) error {
	s.flush()
	file, err := os.Open(s.summaries.Name())
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<26)
	for scanner.Scan() {
		var summary stateSummary
		if err := json.Unmarshal(scanner.Bytes(), &summary); err != nil {
			return err
		}
		visit(summary)
	}
	return scanner.Err()
}

// level is the states waiting at one depth, on disk.
type level struct {
	file    *os.File
	writer  *bufio.Writer
	encoder *gob.Encoder
	count   int
}

func (s *spill) newLevel(depth int) (*level, error) {
	file, err := os.Create(filepath.Join(s.dir, fmt.Sprintf("level-%04d.gob", depth)))
	if err != nil {
		return nil, err
	}
	writer := bufio.NewWriterSize(file, 1<<20)
	return &level{file: file, writer: writer, encoder: gob.NewEncoder(writer)}, nil
}

func (l *level) put(w waiting) {
	if err := l.encoder.Encode(w); err != nil {
		panic(fmt.Sprintf("exploration: write waiting state: %v", err))
	}
	l.count++
}

// reader closes the level for writing and reads it back from the start.
func (l *level) reader() (*gob.Decoder, func(), error) {
	if err := l.writer.Flush(); err != nil {
		return nil, nil, err
	}
	if _, err := l.file.Seek(0, io.SeekStart); err != nil {
		return nil, nil, err
	}
	done := func() {
		name := l.file.Name()
		_ = l.file.Close()
		_ = os.Remove(name)
	}
	return gob.NewDecoder(bufio.NewReaderSize(l.file, 1<<20)), done, nil
}
