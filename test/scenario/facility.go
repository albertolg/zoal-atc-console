package scenario

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// elsewhere is an airport no scenario works.
const elsewhere = "ELSEWHERE"

// atElsewhere puts the aircraft with the same role at another airport, whose
// position has the channel this one has.
func (h *Harness) atElsewhere() {
	h.Station(contract.StationView{ID: "ELSEWHERE_POS", Facility: elsewhere, FrequencyHz: h.station.FrequencyHz})
}

// assertWorked is which airport the role's record is about, and how many of the
// pilot's turns it counts there.
func (h *Harness) assertWorked(t testing.TB, facility string, turns uint64, why string) {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var record struct {
		Facility   string `json:"facility"`
		PilotTurns uint64 `json:"pilotTurns"`
	}
	require.NoError(t, DecodeState(snapshot, &record))
	assert.Equal(t, facility, record.Facility)
	assert.Equal(t, turns, record.PilotTurns, why)
}

// AssertStartsAfreshElsewhere has a pilot call this position at home and then
// the same role at another airport, and requires each to have heard one turn.
func AssertStartsAfreshElsewhere(t testing.TB, h *Harness, home string) {
	t.Helper()
	_, err := h.Pilot(context.Background(), "radio check")
	require.NoError(t, err)
	h.assertWorked(t, home, 1, "the first call")

	h.atElsewhere()
	_, err = h.Pilot(context.Background(), "radio check")
	require.NoError(t, err)
	h.assertWorked(t, elsewhere, 1, "the last field's turns are not this one's")
}

// AssertKeptWhilePassing has a pilot call this position at home and then pass
// another airport on some other channel, and requires the record to stand.
func AssertKeptWhilePassing(t testing.TB, h *Harness, home string) {
	t.Helper()
	_, err := h.Pilot(context.Background(), "radio check")
	require.NoError(t, err)

	h.atElsewhere()
	h.Tune(h.station.FrequencyHz + 25000)
	_, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	h.assertWorked(t, home, 1, "passing a field is not calling it")
}
