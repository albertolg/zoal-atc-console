package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Twice a second while it moves on the ground, once while it stands, and the client's
// own rate in the air.
func TestTheRateAskedForFollowsTheAircraft(t *testing.T) {
	var c cadence
	now := time.Now()
	for _, r := range []struct {
		says     string
		after    time.Duration
		kts      float64
		airborne bool
		want     time.Duration
	}{
		{says: "first seen, at its stand", want: taxiInterval},
		{says: "not yet long enough to be parked", after: parkedAfter - time.Second, want: taxiInterval},
		{says: "parked", after: time.Second, want: parkedInterval},
		{says: "parked, and its position trembles", after: time.Minute, kts: 0.3, want: parkedInterval},
		{says: "pushed back", after: time.Second, kts: 3, want: taxiInterval},
		{says: "waits behind another", after: 5 * time.Second, want: taxiInterval},
		{says: "taxies on", after: 4 * time.Second, kts: 12, want: taxiInterval},
		{says: "waits again, counted from when it stopped", after: 9 * time.Second, want: taxiInterval},
		{says: "rolls", after: time.Second, kts: 120, want: taxiInterval},
		{says: "is off", after: time.Second, kts: 150, airborne: true},
		{says: "hovers", after: time.Minute, airborne: true},
		{says: "is down, and has only just stopped", after: time.Second, want: taxiInterval},
		{says: "is parked again", after: parkedAfter, want: parkedInterval},
	} {
		now = now.Add(r.after)
		assert.Equal(t, r.want, c.wanted(&wire.TelemetrySnapshot{OnGround: !r.airborne, GroundspeedKts: r.kts}, now), r.says)
	}
	for interval := range profiles {
		assert.LessOrEqual(t, 3*interval, DefaultReconnectQuiet, "a silent holder is one that missed three reports")
	}
}
