package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// aal2357 is AAL2357 at Denver in kden/8, on the final to 35L at 9,000 feet as it
// reported the field in sight, 8.1 miles out. It heard "cleared visual approach runway
// three five left" two minutes later, 1.5 miles out and still at 9,000 feet, and turned
// back down the final at the arrivals behind it.
func aal2357() *flownOn {
	a := denverArrival("35L", 39.698983, -104.666848, 9000, 358.3, 191)
	a.m.surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{AirportID: "KDEN", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "35L", LatitudeDeg: 39.8316, LongitudeDeg: -104.6606}, {Ident: "17R", LatitudeDeg: 39.8647, LongitudeDeg: -104.6602}}}}}, true, nil
	})
	a.m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KDEN", Country: "United States", LatitudeDeg: 39.8617, LongitudeDeg: -104.6732, ElevationFt: 5434,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: -8, MagneticVariationKnown: true,
			Procedures: []contract.Procedure{denverILS("I35L", "35L", "AIMMR", "FRONZ", 353)}}, true, nil
	})
	a.input.Flight.Callsign = "AAL2357"
	a.m.weather = contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
		return contract.Observation{Station: "KDEN", ObservedAt: a.input.OccurredAt, VisibilityMeters: 16000}, true, nil
	})
	return a
}

// seesTheField is the pilot pressing "field in sight", and what is said to it.
func (a *flownOn) seesTheField(t *testing.T) *contract.Transmission {
	t.Helper()
	pressed := a.input
	pressed.Kind = contract.InputPilotTranscript
	pressed.Transcript = &contract.Transcript{Text: "field in sight", Confidence: 1, TurnID: "sight",
		Selection: &contract.Selection{Key: menuFieldSight}}
	return a.dispatched(t, pressed)
}

func (a *flownOn) dispatched(t *testing.T, input contract.Input) *contract.Transmission {
	t.Helper()
	outcome, err := a.m.dispatch(t.Context(), a.state, contract.Turn{Input: input, State: encodeState(a.state)})
	require.NoError(t, err)
	a.reduce(t, outcome.Events...)
	return outcome.Transmission
}

// after is the next report, that much later and flown straight on.
func (a *flownOn) after(t *testing.T, elapsed time.Duration) *contract.Transmission {
	t.Helper()
	at := a.input.World.Ownship.Ahead(elapsed)
	a.input.World.Ownship.LatitudeDeg, a.input.World.Ownship.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
	a.input.EventID, a.input.OccurredAt = "after", a.input.OccurredAt.Add(elapsed)
	a.input.World.ObservedAt = a.input.OccurredAt
	report := a.input
	report.Kind = contract.InputWorldChanged
	return a.dispatched(t, report)
}

func (a *flownOn) droppedFromTheLine(t *testing.T, said *contract.Transmission) {
	t.Helper()
	word := a.input
	word.Kind = contract.InputDeliveryResult
	word.Delivery = &contract.DeliveryResult{TransmissionID: said.ID, Reason: contract.DeliveryStale}
	a.dispatched(t, word)
}

func TestAVisualIsNotSaidOnceItCannotBeFlown(t *testing.T) {
	a := aal2357()
	decided := a.input.OccurredAt
	said := a.seesTheField(t)
	require.NotNil(t, said)
	require.Contains(t, said.Text, "cleared visual approach runway three five left")
	require.False(t, said.StaleAt.IsZero())
	assert.WithinDuration(t, decided.Add(turnedOnFor), said.StaleAt, 0, "9,000 feet is 7.5 miles at the steepest a visual is cleared for")
	a.input.OccurredAt = decided.Add(2*time.Minute + 5*time.Second)
	at := a.input.World.Ownship.Ahead(2*time.Minute + 5*time.Second)
	a.input.World.Ownship.LatitudeDeg, a.input.World.Ownship.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
	a.input.World.ObservedAt = a.input.OccurredAt
	a.droppedFromTheLine(t, said)
	require.Nil(t, a.state.Approach)
	assert.True(t, a.state.FieldInSight, "the report stands")
	assert.Equal(t, decided, a.state.OwedSince, "what replaces it has waited as long")
	next := a.after(t, 2*time.Second)
	if next != nil {
		assert.NotContains(t, next.Text, "cleared visual", "thousands of feet above the runway")
	}
}

// Its approach is joined at 9,000 feet, and it was at 9,000: not too high for that, and
// cleared for the ILS in place of the visual, 1.5 miles from the runway.
func TestAnAircraftOverTheRunwayAtItsJoiningAltitudeIsNotCleared(t *testing.T) {
	a := aal2357()
	a.input.World.Ownship.LatitudeDeg, a.input.World.Ownship.LongitudeDeg = 39.808508, -104.671099
	f := a.finalTo(t, "35L")
	require.InDelta(t, a.input.World.Ownship.AltitudeFtMSL, f.interceptFt, 0)
	said := a.after(t, 2*time.Second)
	require.NotNil(t, said)
	assert.NotContains(t, said.Text, "cleared")
	assert.Contains(t, said.Text, "vectors")
	// Further out on the same final it comes down in time.
	a = aal2357()
	assert.False(t, f.tooHighOnFinal(a.input.World.Ownship))
}

// Low enough to fly it still, it is cleared again, from the first one's place in line.
func TestAVisualDroppedIsSaidAgainWhereItCanBeFlown(t *testing.T) {
	a := aal2357()
	a.input.World.Ownship.AltitudeFtMSL = 7000
	decided := a.input.OccurredAt
	said := a.seesTheField(t)
	require.NotNil(t, said)
	assert.Greater(t, said.StaleAt.Sub(decided), time.Minute)
	a.droppedFromTheLine(t, said)
	again := a.after(t, 60*time.Second)
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "cleared visual approach runway three five left")
	assert.Equal(t, decided, again.OwedSince)
	assert.False(t, again.StaleAt.IsZero())
	assert.Zero(t, a.state.Resaid-1, "said again once; the one dropped is not a silent cockpit")
}

// A clearance that names the fix it begins at is true until the aircraft is there.
func TestAClearanceFromAFixIsTrueUntilTheFix(t *testing.T) {
	a := aal2357()
	fix := a.input.World.Ownship.Position()
	fix = fix.Destination(358.3, 6)
	a.m.fixes = contract.FixesFunc(func(context.Context, string, float64, float64) (contract.Fix, bool, error) {
		return contract.Fix{Ident: "PURRL", LatitudeDeg: fix.LatitudeDeg, LongitudeDeg: fix.LongitudeDeg}, true, nil
	})
	life := a.m.clearanceLife(t.Context(), a.input, Clearance{Kind: "ils", Runway: "35L", From: "PURRL"})
	assert.InDelta(t, 6/191.0*3600, life.Seconds(), 1)
	var nowhere geo.Point
	a.input.World.Ownship.LatitudeDeg, a.input.World.Ownship.LongitudeDeg = nowhere.LatitudeDeg, nowhere.LongitudeDeg
	assert.Zero(t, a.m.clearanceLife(t.Context(), a.input, Clearance{Kind: "ils", Runway: "35L", From: "PURRL"}))
}
