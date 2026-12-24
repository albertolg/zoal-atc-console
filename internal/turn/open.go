package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotOpen   = errors.New("turn: no such turn is open")
	ErrFinishing = errors.New("turn: turn is already finishing")
)

// Started is what is known about a turn the moment the button goes down.
type Started struct {
	TurnID     string
	FlightID   string
	SessionID  string
	Sequence   uint64
	Radio      RadioCapture
	CapturedAt time.Time
}

type capture struct {
	start     Started
	finishing bool
}

// OpenTurns holds the turns open on this socket edge between audio_start and
// the transcript that closes them. It holds no audio: a live socket's
// unfinished turns are the deliberate exception to stateless console
// components, and all that is unfinished here is a turn's metadata.
type OpenTurns struct {
	mu    sync.Mutex
	turns map[string]*capture
	order Order
}

func NewOpenTurns(order Order) (*OpenTurns, error) {
	if order == nil {
		return nil, fmt.Errorf("turn: an order is required")
	}
	return &OpenTurns{turns: map[string]*capture{}, order: order}, nil
}

func (o *OpenTurns) Begin(start Started) error {
	if strings.TrimSpace(start.TurnID) == "" || strings.TrimSpace(start.FlightID) == "" || start.CapturedAt.IsZero() {
		return fmt.Errorf("turn: turn, flight and capture time are required")
	}
	if start.Radio.Certain && (start.Radio.FrequencyHz == 0 || start.Radio.ObservedAt.IsZero()) {
		return fmt.Errorf("turn: certain radio capture requires frequency and observation time")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, exists := o.turns[start.TurnID]; exists {
		return fmt.Errorf("turn: turn %s already exists", start.TurnID)
	}
	o.turns[start.TurnID] = &capture{start: start}
	return nil
}

func (o *OpenTurns) Cancel(turnID string) {
	o.mu.Lock()
	delete(o.turns, turnID)
	o.mu.Unlock()
}

// Claim closes a turn the aircraft transcribed. The turn is given its
// per-flight ordinal, and its capture facts — above all the radio frozen when
// the button went down — are handed back for the transcript to carry.
//
// A failure leaves the turn in place so a retry finds it; the ordinal store
// answers a retried turn with the ordinal it already has.
func (o *OpenTurns) Claim(ctx context.Context, turnID string) (Started, uint64, error) {
	o.mu.Lock()
	turn := o.turns[turnID]
	if turn == nil {
		o.mu.Unlock()
		return Started{}, 0, ErrNotOpen
	}
	if turn.finishing {
		o.mu.Unlock()
		return Started{}, 0, ErrFinishing
	}
	turn.finishing = true
	start := turn.start
	o.mu.Unlock()

	ordinal, err := o.order.Assign(ctx, start.FlightID, start.TurnID)
	o.mu.Lock()
	defer o.mu.Unlock()
	if err != nil {
		if current := o.turns[turnID]; current != nil {
			current.finishing = false
		}
		return Started{}, 0, err
	}
	delete(o.turns, turnID)
	return start, ordinal, nil
}
