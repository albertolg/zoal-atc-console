package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// descendingViaAsking is an aircraft cleared to descend via CANUC7, with the
// pilot's next calls judged as the scenario says.
func descendingViaAsking(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, next...)}
	h := intoVancouverHearing(t, model, "08R", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, eastOfBooth(66, 440))
	cleared := observed(t, h, eastOfBooth(66, 440))
	require.NotNil(t, cleared)
	require.Contains(t, cleared.Text, "descend via the CANUC seven arrival")
	require.True(t, centerState(t, h).DescendVia)
	return h
}

// A deviating aircraft has left the path the arrival's altitudes are published
// along, so the deviation cancels the descend-via clearance and comes with an
// altitude to maintain (FAA JO 7110.65 2-6-4, 4-5-7; AIM 5-4-1).
func TestADeviationOffTheArrivalCancelsDescendViaWithAnAltitude(t *testing.T) {
	h := descendingViaAsking(t, judgementStub{Intent: "weather_deviation", Confidence: 0.92})

	heard, err := h.Pilot(context.Background(), "request radar vectors for arrival to avoid weather in front")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, deviations left and right of course approved, descend and maintain one zero thousand.",
		heard.Transmission.Text)
	assert.True(t, heard.Transmission.RequiresReadback)
	state := centerState(t, h)
	assert.False(t, state.DescendVia)
	assert.True(t, state.ViaCancelled)
	require.NotNil(t, state.Assigned)
	assert.Equal(t, 10000, state.Assigned.AltitudeFt, "it keeps coming down")

	// The arrival is not given back unprompted while the aircraft is off it:
	// only the pilot knows when the weather is behind them.
	later := observed(t, h, eastOfBooth(40, 440))
	if later != nil {
		assert.NotContains(t, later.Text, "descend via")
	}
}

// An arrival taken off its descend-via clearance keeps descending. It is not
// given a level it may pass before hearing it, and is not asked to verify a
// level for continuing down.
func TestADeviationOffTheArrivalKeepsTheAircraftDescending(t *testing.T) {
	h := descendingViaAsking(t, judgementStub{Intent: "weather_deviation", Confidence: 0.92})
	passing := eastOfBooth(60, 440)
	passing.Ownship.AltitudeFtMSL = 37250
	h.World(passing)

	heard, err := h.Pilot(context.Background(), "request left heading one four zero due to weather")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.NotContains(t, heard.Transmission.Text, "three seven zero")
	assert.Contains(t, heard.Transmission.Text, "descend and maintain one zero thousand")

	for _, feet := range []float64{36900, 36000, 30000} {
		lower := eastOfBooth(58, 440)
		lower.Ownship.AltitudeFtMSL = feet
		if said := observed(t, h, lower); said != nil {
			assert.NotContains(t, said.Text, "verify", "at %v feet", feet)
		}
	}
}

// "Clear of weather, request direct" to a fix on the arrival rejoins it with
// its altitudes: "proceed direct LEMON, descend via the MUDDE THREE arrival"
// (FAA JO 7110.65 4-5-7). Vancouver is Canadian, so it is said "rejoin STAR".
func TestClearOfWeatherADirectToTheArrivalRejoinsItWithDescendVia(t *testing.T) {
	h := descendingViaAsking(t,
		judgementStub{Intent: "weather_deviation", Confidence: 0.92},
		judgementStub{Intent: "direct_request", Confidence: 0.93, Slots: map[string]string{"fix": "VITEV"}},
	)
	_, err := h.Pilot(context.Background(), "request deviation for weather")
	require.NoError(t, err)
	h.World(eastOfBooth(30, 440))

	heard, err := h.Pilot(context.Background(), "clear of weather, request direct VITEV")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Contains(t, heard.Transmission.Text, "TEST123, proceed direct VITEV rejoin STAR, descend via the CANUC seven arrival")
	assert.True(t, heard.Transmission.RequiresReadback)
	state := centerState(t, h)
	assert.True(t, state.DescendVia)
	assert.False(t, state.ViaCancelled)
	assert.Nil(t, state.Assigned, "the arrival's altitudes replace the deviation's")
}

// A pilot asking to rejoin with no fix named is put back on at the next fix
// ahead on the arrival, with its altitudes.
func TestBackToTheArrivalWithNoFixRejoinsAtTheNextFixAhead(t *testing.T) {
	h := descendingViaAsking(t,
		judgementStub{Intent: "weather_deviation", Confidence: 0.92},
		judgementStub{Intent: "direct_request", Confidence: 0.9, Slots: map[string]string{"heading": "160"}},
	)
	_, err := h.Pilot(context.Background(), "request deviation for weather")
	require.NoError(t, err)
	require.True(t, centerState(t, h).ViaCancelled)
	h.World(eastOfBooth(30, 440))

	heard, err := h.Pilot(context.Background(), "request heading 160, back to arrival")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Contains(t, heard.Transmission.Text, "rejoin STAR, descend via the CANUC seven arrival")
	assert.True(t, heard.Transmission.RequiresReadback)
	state := centerState(t, h)
	assert.True(t, state.DescendVia)
	assert.False(t, state.ViaCancelled)
}

// A deviation lasts minutes, so traffic far off, or well above or below, is not
// a reason to refuse one.
func TestFarTrafficDoesNotStopADeviation(t *testing.T) {
	h := descendingViaAsking(t, judgementStub{Intent: "weather_deviation", Confidence: 0.92})
	world := participant(eastOfBooth(66, 440), "far", 300, 24, 38800, 90, 440)
	world = participant(world, "below", 330, 6, 30000, 270, 440)
	h.World(world)

	heard, err := h.Pilot(context.Background(), "request radar vectors to avoid weather")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Contains(t, heard.Transmission.Text, "deviations left and right of course approved")
}
