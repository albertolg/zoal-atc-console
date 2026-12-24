package approach_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// turning is a field landing 08R until the test turns it round, as a new
// METAR does.
type turning struct {
	mu     sync.Mutex
	runway string
}

func (f *turning) set(runway string) { f.mu.Lock(); f.runway = runway; f.mu.Unlock() }

func turningField(t *testing.T, model contract.LanguageModel, world contract.WorldView) (*scenario.Harness, *turning, string) {
	t.Helper()
	inUse := &turning{runway: "08R"}
	field := cyow
	field.Procedures = []contract.Procedure{ils08R, ils26L}
	h := working(t, approach.Dependencies{
		Model: model, Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			inUse.mu.Lock()
			defer inUse.mu.Unlock()
			return contract.RunwayInUse{Runway: inUse.runway}, true, nil
		}),
	})
	h.World(world)
	result, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, inUse, result.Transmission.Text
}

// An arrival told to expect the runway in use is told again when the field
// turns round, before it is cleared for anything (#1230). Before, Approach
// went on running it onto the old final.
func TestAnArrivalFollowsTheFieldWhenItTurnsRound(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "3000"}},
	}}
	h, field, said := turningField(t, model, relativeTo(40, 6, 99, 15000))
	require.Contains(t, said, "Expect ILS runway zero eight right approach.")
	_, err := h.Pilot(context.Background(), "descend and maintain three thousand, test one two three")
	require.NoError(t, err)

	field.set("26L")
	changed, err := h.Advance(flown).World(relativeTo(38, 6, 99, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, changed.Transmission)
	assert.Equal(t, "TEST123, runway change. Expect ILS runway two six left approach.", changed.Transmission.Text)
	state := approachState(t, h)
	assert.Equal(t, "26L", state.Runway)
	assert.Equal(t, "26L", state.FieldRunway)
	assert.Nil(t, state.Vectoring)

	again, err := h.Advance(flown).World(relativeTo(37, 6, 99, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "runway change", "said once")
	}
}

// A runway the pilot asked for is theirs, and stays when the field turns.
func TestARunwayThePilotAskedForStaysWhenTheFieldTurns(t *testing.T) {
	h, field, said := turningField(t, judging("check_in", 0.95, map[string]string{"runway": "08R"}),
		relativeTo(40, 6, 99, 15000))
	require.Contains(t, said, "zero eight right")
	assert.Empty(t, approachState(t, h).FieldRunway)

	field.set("26L")
	result, err := h.Advance(flown).World(relativeTo(38, 6, 99, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "runway change")
	}
	assert.Equal(t, "08R", approachState(t, h).Runway)
}

// On vectors to the old final, the vectors end with the change and the next
// report starts them to the new one.
func TestVectorsToTheOldFinalEndWhenTheFieldTurns(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "3000"}},
		{Intent: "readback", Confidence: 0.95},
	}}
	h, field, _ := turningField(t, model, relativeTo(40, 6, 99, 15000))
	_, err := h.Pilot(context.Background(), "descend and maintain three thousand, test one two three")
	require.NoError(t, err)
	near, err := h.Advance(flown).World(relativeTo(-2, 6, 279, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, near.Transmission)
	require.NotNil(t, approachState(t, h).Vectoring, "on vectors to 08R: %s", near.Transmission.Text)
	_, err = h.Pilot(context.Background(), strings.TrimPrefix(near.Transmission.Text, "TEST123, "))
	require.NoError(t, err)

	field.set("26L")
	var changed string
	for i := 0; i < 3 && changed == ""; i++ {
		result, err := h.Advance(flown).World(relativeTo(-2, 8, 279, 8000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil && strings.Contains(result.Transmission.Text, "runway change") {
			changed = result.Transmission.Text
		}
	}
	assert.Equal(t, "TEST123, runway change. Expect ILS runway two six left approach.", changed)
	state := approachState(t, h)
	assert.Equal(t, "26L", state.Runway)
	if state.Vectoring != nil {
		assert.Equal(t, "26L", state.Vectoring.Runway, "never vectors to the old final")
	}
}
