package contract

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// LandingPlace is one arrival's line in a field's landing order.
//
// Arrivals to one runway can be worked by several positions, and none of them reads
// another's state. What each has to know of the others' arrivals before it turns its own
// in is here.
type LandingPlace struct {
	FlightID string `json:"flightId"`
	// Runway is the one it is to land on.
	Runway string `json:"runway"`
	// StationID is the position that wrote the line, the one working the arrival.
	StationID string `json:"stationId,omitempty"`
	// Cleared is a clearance for the approach to that runway, standing.
	Cleared bool `json:"cleared,omitempty"`
	// At is when the line was written and Until when it lapses if nobody writes it
	// again. Both are the time of the report it was decided on, so a replay reads them
	// as the flight did.
	At    time.Time `json:"at"`
	Until time.Time `json:"until"`
}

func (p *LandingPlace) Validate() error {
	if strings.TrimSpace(p.FlightID) == "" || strings.TrimSpace(p.Runway) == "" {
		return fmt.Errorf("atc contract: a landing place needs a flight and a runway")
	}
	if p.At.IsZero() || !p.Until.After(p.At) {
		return fmt.Errorf("atc contract: a landing place needs a time and an expiry after it")
	}
	return nil
}

// LandingOrder is the port to a field's landing order. It holds no policy: which
// arrival waits for which is the reader's to decide.
//
// Read, decide, record. A record is refused where somebody else has recorded since the
// revision read, so two positions deciding at one moment cannot both miss the other.
type LandingOrder interface {
	// Landing is the field's order and its revision. A field nobody has recorded for
	// has none, at revision zero. Lapsed lines are the reader's to leave out.
	Landing(ctx context.Context, facility string) (places []LandingPlace, revision int64, err error)
	// RecordLanding replaces the order if it is still at revision, and says whether it
	// did.
	RecordLanding(ctx context.Context, facility string, revision int64, places []LandingPlace) (bool, error)
}
