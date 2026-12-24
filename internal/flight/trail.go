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

// Trails is where each flight has been: the record the flight record is not,
// because that one holds only the latest report. Nothing decides anything
// from it. It exists so an operator can lay what an aircraft actually flew
// beside what it was told to fly, which is how a bad vector or a late descent
// is seen at all.
//
// Implementations thin it — a telemetry frame every half second is far more
// than a line on a map needs — and bound it, and must ignore a point older
// than the last one kept, because reports can be redelivered late.
type Trails interface {
	Extend(ctx context.Context, flightID string, point TrailPoint) error
	// Forget drops the trail when the pilot says the journey is over, so the
	// next flight from the same installation starts a line of its own.
	Forget(ctx context.Context, flightID string) error
}
