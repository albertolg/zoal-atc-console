package traffic

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is a Store in one process, for tests and for a console run
// without Redis sharing.
type MemoryStore struct {
	mu           sync.Mutex
	participants map[string]Participant
	now          func() time.Time
}

// NewMemoryStore returns an empty store. now may be nil (time.Now is used).
func NewMemoryStore(now func() time.Time) *MemoryStore {
	if now == nil {
		now = time.Now
	}
	return &MemoryStore{
		participants: make(map[string]Participant),
		now:          now,
	}
}

func (s *MemoryStore) PutParticipant(_ context.Context, p Participant) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if p.FlightID == "" {
		return false, nil
	}

	if existing, exists := s.participants[p.FlightID]; exists {
		if existing.ObservedAt.After(p.ObservedAt) {
			return false, nil
		}
	}

	s.participants[p.FlightID] = p
	return true, nil
}

// RemoveParticipant takes a flight out of the picture at once.
func (s *MemoryStore) RemoveParticipant(_ context.Context, flightID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.participants, flightID)
	return nil
}

func (s *MemoryStore) Participants(_ context.Context, now time.Time, maxAge time.Duration) ([]Participant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var result []Participant
	for _, p := range s.participants {
		if now.Sub(p.ObservedAt) <= maxAge {
			result = append(result, p)
		}
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].FlightID < result[j].FlightID
	})

	return result, nil
}

var _ Store = (*MemoryStore)(nil)

// MemoryLedger is a Ledger in one process, for tests and for a console run
// alone.
type MemoryLedger struct {
	mu      sync.Mutex
	cockpit map[string]*heldBy
	relayed map[string]time.Time
}

// heldBy is what one cockpit holds: when its last frame was claimed, the
// sequence, and each target's version.
type heldBy struct {
	at      time.Time
	claimed bool
	seq     uint64
	targets map[string]int64
}

// NewMemoryLedger returns a ledger in which no cockpit holds anything.
func NewMemoryLedger() *MemoryLedger {
	return &MemoryLedger{cockpit: map[string]*heldBy{}, relayed: map[string]time.Time{}}
}

func (l *MemoryLedger) held(pilot string) *heldBy {
	h, ok := l.cockpit[pilot]
	if !ok {
		h = &heldBy{targets: map[string]int64{}}
		l.cockpit[pilot] = h
	}
	return h
}

func (l *MemoryLedger) Frame(_ context.Context, pilot string, now time.Time, interval time.Duration, near []Version) (Plan, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.held(pilot)
	if h.claimed && now.Sub(h.at) < interval {
		return Plan{}, false, nil
	}
	h.at, h.claimed = now, true
	h.seq++
	plan := Plan{Seq: h.seq}
	current := make(map[string]int64, len(near))
	for _, v := range near {
		had, ok := h.targets[v.ID]
		switch {
		case !ok:
			plan.Send = append(plan.Send, v.ID)
			current[v.ID] = v.At
		case v.At != 0 && had != v.At:
			plan.Send = append(plan.Send, v.ID)
			current[v.ID] = v.At
		default:
			current[v.ID] = had
		}
	}
	for id := range h.targets {
		if _, ok := current[id]; !ok {
			plan.Removed = append(plan.Removed, id)
		}
	}
	sort.Strings(plan.Removed)
	h.targets = current
	return plan, true, nil
}

func (l *MemoryLedger) Relayed(_ context.Context, pilots []string, target string) ([]uint64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	seqs := make([]uint64, 0, len(pilots))
	for _, pilot := range pilots {
		h := l.held(pilot)
		h.seq++
		if _, ok := h.targets[target]; !ok {
			h.targets[target] = 0
		}
		seqs = append(seqs, h.seq)
	}
	return seqs, nil
}

func (l *MemoryLedger) RelayDue(_ context.Context, pilot string, observed time.Time, interval time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	last, ok := l.relayed[pilot]
	if ok && observed.Sub(last) < interval && !observed.Before(last) {
		return false, nil
	}
	l.relayed[pilot] = observed
	return true, nil
}

var _ Ledger = (*MemoryLedger)(nil)
