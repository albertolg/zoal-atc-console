package traffic

import (
	"context"
	"time"
)

// Participant is the newest drawable state of one aircraft: a connected
// pilot's, from their telemetry, or an AI aircraft's, under its simulated
// flight ID (flight.Simulated) and at a sample time up to the lookahead
// ahead of the clock.
type Participant struct {
	FlightID string `json:"flight_id"`
	ModeS    uint32 `json:"mode_s"`
	Callsign string `json:"callsign"`
	ICAOType string `json:"icao_type"`
	Livery   string `json:"livery,omitempty"`
	// Destination is where the flight filed to, where it filed.
	Destination string    `json:"destination,omitempty"`
	State       State     `json:"state"`
	ObservedAt  time.Time `json:"observed_at"`
	// SampledAt is when State was true, where that is known better than
	// ObservedAt: a pilot's report on the simulator's own clock (#1129). A
	// cockpit interpolates on it; freshness is ObservedAt's.
	SampledAt time.Time `json:"sampled_at,omitzero"`
}

// DrawnAt is the moment a cockpit should draw State at.
func (p *Participant) DrawnAt() time.Time {
	if !p.SampledAt.IsZero() {
		return p.SampledAt
	}
	return p.ObservedAt
}

// Store is the traffic picture shared by every console against one Redis.
type Store interface {
	// PutParticipant records p unless what is stored for that flight was
	// observed later. It reports whether p was kept.
	PutParticipant(ctx context.Context, p Participant) (bool, error)
	// Participants returns every participant observed within maxAge of now.
	Participants(ctx context.Context, now time.Time, maxAge time.Duration) ([]Participant, error)
}
