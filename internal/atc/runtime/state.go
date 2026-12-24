package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var ErrStateConflict = errors.New("atc runtime: controller state changed")

type StateRef struct {
	FlightID string
	Role     contract.Role
	// Station is the position whose memory this is, for a role that keeps
	// memory per position (docs/architecture/positions.md). Empty is the
	// role-wide record every role kept before, and still keeps until it is
	// switched over.
	Station string
}

type Snapshot struct {
	Version uint64
	Body    json.RawMessage
	// WorkedThrough is the highest turn ordinal of the pilot's this role has
	// finished working: the turns it has decided something about. A turn the
	// console has captured beyond it is one this role is still hearing.
	WorkedThrough uint64
}

type CommitStatus uint8

const (
	CommitApplied CommitStatus = iota + 1
	CommitDuplicate
	CommitConflict
)

// CommittedTurn is the durable outbox record saved in the same atomic write as
// controller state and input deduplication. It lets a reclaimed input publish
// the original outcome without running controller policy a second time.
type CommittedTurn struct {
	StateVersion uint64           `json:"state_version"`
	Outcome      contract.Outcome `json:"outcome"`
	// DecidedAt is when the turn was decided, kept with it so an outcome
	// published again after recovery says when it was decided rather than
	// when it was recovered. Zero for a turn committed before it was kept.
	DecidedAt time.Time `json:"decided_at"`
}

type CommitResult struct {
	Status CommitStatus
	Turn   CommittedTurn
}

// CommitRequest is one atomic write of controller state, the processed-input
// inbox and the durable outbox.
type CommitRequest struct {
	Ref     StateRef
	EventID string
	// Expected is the version the turn was decided against. The commit is
	// refused when the stored version has moved, whether or not the turn
	// changed anything: an outcome always names the state it was taken on.
	Expected uint64
	Body     json.RawMessage
	Turn     CommittedTurn
	// WorkedThrough is the pilot's turn this input was, where it was one. It
	// only ever moves the stored mark forward.
	WorkedThrough uint64
	// Unchanged marks a turn that decided nothing — no events, and a reducer
	// that returned the state it was handed. Such a turn is recorded but does
	// not consume a version.
	//
	// It matters because a controller is asked far more often than it decides.
	// An aircraft moving puts a world change in front of every role working it
	// every couple of seconds, and almost all of those are declined in a
	// microsecond. If each one took a version, no turn slower than the world
	// could ever commit — which is every turn that calls a language model, and
	// so every turn a pilot is waiting on.
	Unchanged bool
}

// StateStore persists controller-private opaque state and the processed-input
// inbox atomically.
type StateStore interface {
	Load(context.Context, StateRef) (Snapshot, error)
	LoadTurn(context.Context, StateRef, string) (CommittedTurn, bool, error)
	Commit(context.Context, CommitRequest) (CommitResult, error)
}

// PositionIndex is which positions of a role hold a record of a flight, so an
// input addressed to no position — the pilot pressing "new flight" — reaches
// every one of them. A store keeping per-position records implements it.
type PositionIndex interface {
	Positions(ctx context.Context, flightID string, role contract.Role) ([]string, error)
}

type memoryEntry struct {
	snapshot  Snapshot
	processed map[string]CommittedTurn
}

// MemoryStateStore is the deterministic scenario-harness implementation. The
// production adapter is RedisStateStore.
type MemoryStateStore struct {
	mu      sync.Mutex
	entries map[StateRef]*memoryEntry
}

func NewMemoryStateStore() *MemoryStateStore {
	return &MemoryStateStore{entries: map[StateRef]*memoryEntry{}}
}

func (s *MemoryStateStore) Load(_ context.Context, ref StateRef) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[ref]
	if entry == nil {
		return Snapshot{}, nil
	}
	return cloneSnapshot(entry.snapshot), nil
}

func (s *MemoryStateStore) LoadTurn(_ context.Context, ref StateRef, eventID string) (CommittedTurn, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[ref]
	if entry == nil {
		return CommittedTurn{}, false, nil
	}
	turn, ok := entry.processed[eventID]
	return turn, ok, nil
}

func (s *MemoryStateStore) Commit(_ context.Context, request CommitRequest) (CommitResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[request.Ref]
	if entry == nil {
		entry = &memoryEntry{processed: map[string]CommittedTurn{}}
		s.entries[request.Ref] = entry
	}
	if committed, ok := entry.processed[request.EventID]; ok {
		return CommitResult{Status: CommitDuplicate, Turn: committed}, nil
	}
	if entry.snapshot.Version != request.Expected {
		return CommitResult{Status: CommitConflict}, nil
	}
	if !request.Unchanged {
		entry.snapshot = Snapshot{
			Version:       request.Expected + 1,
			Body:          append(json.RawMessage(nil), request.Body...),
			WorkedThrough: entry.snapshot.WorkedThrough,
		}
	}
	if request.WorkedThrough > entry.snapshot.WorkedThrough {
		entry.snapshot.WorkedThrough = request.WorkedThrough
	}
	entry.processed[request.EventID] = request.Turn
	return CommitResult{Status: CommitApplied, Turn: request.Turn}, nil
}

func cloneSnapshot(snapshot Snapshot) Snapshot {
	snapshot.Body = append(json.RawMessage(nil), snapshot.Body...)
	return snapshot
}

// Positions is every position of a role this store holds a record for.
func (s *MemoryStateStore) Positions(_ context.Context, flightID string, role contract.Role) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var positions []string
	for ref := range s.entries {
		if ref.FlightID == flightID && ref.Role == role && ref.Station != "" {
			positions = append(positions, ref.Station)
		}
	}
	sort.Strings(positions)
	return positions, nil
}
