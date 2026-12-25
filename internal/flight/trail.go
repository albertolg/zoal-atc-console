package flight

import (
	"context"
	"time"
)

// TrailPoint is one place an aircraft was, as it reported it.
type TrailPoint struct {
	At             time.Time `json:"at"`
	LatitudeDeg    float64   `json:"lat"`
	LongitudeDeg   float64   `json:"lon"`
	AltitudeFtMSL  float64   `json:"alt_ft"`
	GroundspeedKts float64   `json:"gs_kts"`
	OnGround       bool      `json:"on_ground,omitempty"`
}

// Trails is where each flight has been; the flight record holds only the
// latest report. No decision reads it. It lets an operator lay what an
// aircraft flew beside what it was told to fly.
//
// Implementations thin the reports to what a line on a map needs and bound
// them, and must ignore a point older than the last one kept, because reports
// can be redelivered late.
type Trails interface {
	Extend(ctx context.Context, flightID string, point TrailPoint) error
	// Forget drops the trail when the pilot says the journey is over, so the
	// next flight from the same installation starts a line of its own.
	Forget(ctx context.Context, flightID string) error
}
