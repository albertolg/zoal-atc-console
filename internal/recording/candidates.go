package recording

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// Catalogue candidates (docs/architecture/lookups.md, the learning loop).
//
// Every question that reaches the open tier is one the catalogue should have
// answered, and each is recorded as a role's "question_looked_up" event: what
// the pilot said, the tools the model called and what came back, and what was
// said or why nothing was. Read out of the recordings and grouped by the tools
// that answered them, they are the catalogue's work list — the same tool and
// argument shape asked five times is a fact or a lookup waiting to be added.

// Candidate is one question the open tier handled.
type Candidate struct {
	Session  string    `json:"session"`
	At       time.Time `json:"at"`
	Role     string    `json:"role"`
	Station  string    `json:"station,omitempty"`
	Said     string    `json:"said"`
	Wanted   string    `json:"wanted,omitempty"`
	Tools    []string  `json:"tools,omitempty"`
	Sentence string    `json:"sentence,omitempty"`
	Refused  string    `json:"refused,omitempty"`
}

// Answered reports that the open tier's sentence was said.
func (c *Candidate) Answered() bool { return c.Sentence != "" }

// lookedUpEvent is the event's payload, as the answer package writes it.
type lookedUpEvent struct {
	Said   string `json:"said"`
	Wanted string `json:"wanted"`
	Open   struct {
		Sentence string `json:"sentence"`
		Refused  string `json:"refused"`
		Grounds  []struct {
			Tool  string            `json:"tool"`
			Args  map[string]string `json:"args"`
			Found bool              `json:"found"`
		} `json:"grounds"`
	} `json:"open"`
}

// Candidates reads every question the open tier handled out of the
// recordings under dir, oldest first.
func Candidates(dir string) ([]Candidate, error) {
	sessions, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("recording: %w", err)
	}
	var found []Candidate
	for _, session := range sessions {
		if !session.IsDir() || !sessionName.MatchString(session.Name()) {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(dir, session.Name(), "outcomes.*"))
		for _, file := range files {
			read, err := candidatesIn(session.Name(), file)
			if err != nil {
				return nil, err
			}
			found = append(found, read...)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].At.Before(found[j].At) })
	return found, nil
}

func candidatesIn(session, path string) ([]Candidate, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("recording: %w", err)
	}
	defer func() { _ = file.Close() }()
	var reader io.Reader = file
	if strings.HasSuffix(path, ".gz") {
		unzipped, err := gzip.NewReader(file)
		if err != nil {
			return nil, fmt.Errorf("recording: %s: %w", path, err)
		}
		defer func() { _ = unzipped.Close() }()
		reader = unzipped
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 1<<20), 16<<20)
	var found []Candidate
	for scanner.Scan() {
		var envelope event.Envelope
		if json.Unmarshal(scanner.Bytes(), &envelope) != nil {
			continue
		}
		var outcome atcruntime.OutcomeEvent
		if json.Unmarshal(envelope.Payload, &outcome) != nil {
			continue
		}
		for _, domain := range outcome.Outcome.Events {
			if !strings.HasSuffix(domain.Kind, ".question_looked_up") {
				continue
			}
			var payload lookedUpEvent
			if json.Unmarshal(domain.Payload, &payload) != nil {
				continue
			}
			candidate := Candidate{Session: session, At: envelope.OccurredAt, Role: string(outcome.Role),
				Station: outcome.StationID, Said: payload.Said, Wanted: payload.Wanted,
				Sentence: payload.Open.Sentence, Refused: payload.Open.Refused}
			for _, ground := range payload.Open.Grounds {
				candidate.Tools = append(candidate.Tools, call(ground.Tool, ground.Args, ground.Found))
			}
			found = append(found, candidate)
		}
	}
	return found, scanner.Err()
}

func call(tool string, args map[string]string, found bool) string {
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+args[key])
	}
	text := tool + "(" + strings.Join(parts, ",") + ")"
	if !found {
		text += " found nothing"
	}
	return text
}

// shape is the tools a candidate needed, without their arguments: the group a
// catalogue entry would cover.
func (c *Candidate) shape() string {
	names := map[string]bool{}
	for _, tool := range c.Tools {
		names[strings.SplitN(tool, "(", 2)[0]] = true
	}
	if len(names) == 0 {
		return "(no tool called)"
	}
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	sort.Strings(list)
	return strings.Join(list, " + ")
}

// Report is the candidates grouped by the tools that answered them, the most
// asked first: the catalogue's work list.
func Report(candidates []Candidate) string {
	if len(candidates) == 0 {
		return "No question reached the open tier in these recordings.\n"
	}
	groups := map[string][]Candidate{}
	for _, candidate := range candidates {
		groups[candidate.shape()] = append(groups[candidate.shape()], candidate)
	}
	shapes := make([]string, 0, len(groups))
	for shape := range groups {
		shapes = append(shapes, shape)
	}
	sort.Slice(shapes, func(i, j int) bool {
		if len(groups[shapes[i]]) != len(groups[shapes[j]]) {
			return len(groups[shapes[i]]) > len(groups[shapes[j]])
		}
		return shapes[i] < shapes[j]
	})
	answered := 0
	for _, candidate := range candidates {
		if candidate.Answered() {
			answered++
		}
	}
	var out strings.Builder
	_, _ = fmt.Fprintf(&out, "%d questions reached the open tier, %d answered, %d refused.\n",
		len(candidates), answered, len(candidates)-answered)
	for _, shape := range shapes {
		group := groups[shape]
		_, _ = fmt.Fprintf(&out, "\n%s — asked %d times\n", shape, len(group))
		for _, candidate := range group {
			_, _ = fmt.Fprintf(&out, "  %s %s %s: %q\n", candidate.At.UTC().Format("2006-01-02 15:04Z"), candidate.Role,
				candidate.Station, candidate.Said)
			if candidate.Wanted != "" {
				_, _ = fmt.Fprintf(&out, "      wanted: %s\n", candidate.Wanted)
			}
			for _, tool := range candidate.Tools {
				_, _ = fmt.Fprintf(&out, "      called: %s\n", tool)
			}
			if candidate.Answered() {
				_, _ = fmt.Fprintf(&out, "      said: %q\n", candidate.Sentence)
			} else {
				_, _ = fmt.Fprintf(&out, "      refused: %s\n", candidate.Refused)
			}
		}
	}
	return out.String()
}
