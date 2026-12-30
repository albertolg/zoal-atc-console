package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// recordedAt is an arrival on vectors where a simulated O'Hare flight has it (kord/25,
// 30 December 2026), level at the altitude it was given, last given a heading since ago.
func recordedAt(t *testing.T, runway string, own placed, since time.Duration) *flownOn {
	t.Helper()
	a := ohareArrival(20, 0, own.track, own.altitudeFt)
	kord := newOhare(t).field
	a.m.inUse = givenRunway{a.input.Flight.ID: runway}
	a.m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) { return kord, true, nil })
	a.m.covering = contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
		return []contract.StationView{a.input.Station}, nil
	})
	level := int(own.altitudeFt)
	a.m.levels = recordedLevels{a.input.Flight.ID: {FlightID: a.input.Flight.ID, AltitudeFt: level, Role: contract.RoleApproach, Station: a.input.Station.ID}}
	ship := &a.input.World.Ownship
	ship.LatitudeDeg, ship.LongitudeDeg, ship.GroundspeedKts, ship.IndicatedAirspeedKts = own.latitude, own.longitude, own.knots, own.knots
	a.input.World.Tracks = nil
	a.state.Runway, a.state.FieldRunway = runway, runway
	a.state.Vectoring = &Vectoring{Runway: runway, Ident: "I" + runway, AltitudeFt: 4000}
	a.state.Assigned = &Assignment{ID: "last", AltitudeFt: level, HeadingDeg: int(own.track), HeadingTrueDeg: own.track,
		At: a.input.OccurredAt.Add(-since), Heard: true, ReadBack: true}
	return a
}

// with puts another arrival there, level at the altitude it was given.
func (a *flownOn) with(id string, other placed) *flownOn {
	a.flying(id, other.latitude, other.longitude, other.altitudeFt, other.knots, other.track, int(other.altitudeFt))
	a.m.levels.(recordedLevels)[id] = contract.LevelAssignment{FlightID: id, AltitudeFt: int(other.altitudeFt), Role: contract.RoleApproach}
	return a
}

// given is the heading it is told in place of the one wanted, and the level, zero for
// what it has. Said is false where it keeps the heading it has.
func (a *flownOn) given(t *testing.T, runway string, wanted float64, amended vectorsAmended) (heading, level int, said bool) {
	t.Helper()
	outcome, said, kept, err := a.m.assignLooked(t.Context(), &recorder{}, a.state, a.input, a.finalTo(t, runway), wanted, amended)
	require.NoError(t, err)
	assert.Equal(t, !said, kept)
	if !said {
		return 0, 0, false
	}
	for _, element := range outcome.Transmission.Elements {
		if element.Heading != nil {
			heading = *element.Heading
		}
		if element.Altitude != nil {
			level = element.Altitude.Feet
		}
	}
	return heading, level, true
}

// aal2476 was on 291 at five thousand, clear of everybody, and was given the way back,
// 045, toward SKW5559 coming south at five thousand. They came within a mile.
func aal2476(t *testing.T, since time.Duration) *flownOn {
	return recordedAt(t, "27R", placed{41.898956, -87.631584, 5000, 290.8, 193.9}, since).
		with("skw5559", placed{42.081574, -87.628015, 5000, 180.8, 226.2})
}

func TestAHeadingIntoAnotherIsNotGivenWhileThePresentOneIsClear(t *testing.T) {
	back := vectorsAmended{Again: true}
	_, _, said := aal2476(t, 106*time.Second).given(t, "27R", 41.6, back)
	assert.False(t, said)

	alone := aal2476(t, 106*time.Second)
	alone.input.World.Tracks = nil
	heading, _, said := alone.given(t, "27R", 41.6, back)
	assert.True(t, said)
	assert.Equal(t, 45, heading)

	emergency := aal2476(t, 106*time.Second)
	emergency.state.Emergency = &Emergency{}
	heading, _, _ = emergency.given(t, "27R", 41.6, back)
	assert.Equal(t, 45, heading, "in distress it waits for nobody")
}

// However clear the present heading stays, it is given another after three minutes.
func TestAnArrivalIsNotKeptOnAHeadingForGood(t *testing.T) {
	_, _, said := aal2476(t, keptFor-time.Second).given(t, "27R", 41.6, vectorsAmended{Again: true})
	assert.False(t, said)
	_, _, said = aal2476(t, keptFor).given(t, "27R", 41.6, vectorsAmended{Again: true})
	assert.True(t, said)
}

// An extension is not put off up to the final: the turn out would take it across.
func TestAnArrivalIsNotKeptUpToAFinal(t *testing.T) {
	keeps := func(southNM float64) bool {
		a := recordedAt(t, "27R", placed{42.0028 - southNM/60, -87.45, 4000, 0, 210}, time.Minute)
		return a.m.mayKeep(t.Context(), a.state, a.input, a.finalTo(t, "27R"), false)
	}
	assert.True(t, keeps(8.5))
	assert.False(t, keeps(3), "a minute from it")
}

// SKW4647 was turned 100 at four thousand toward GJS4528 coming the other way at four
// thousand, and passed it at a mile. The present heading led to the same one.
func TestAHeadingComesWithALevelWhereBothLeadIntoAnother(t *testing.T) {
	a := recordedAt(t, "27R", placed{41.946646, -87.781842, 4000, 54.8, 191}, 76*time.Second).
		with("gjs4528", placed{41.993125, -87.618171, 4000, 225.3, 180.4})
	heading, level, said := a.given(t, "27R", 99, vectorsAmended{})
	assert.True(t, said)
	assert.Equal(t, 100, heading)
	assert.Equal(t, 5000, level)

	taken := recordedAt(t, "27R", placed{41.946646, -87.781842, 4000, 54.8, 191}, 76*time.Second).
		with("gjs4528", placed{41.993125, -87.618171, 4000, 225.3, 180.4}).
		with("five", placed{41.99, -87.62, 5000, 225.3, 180.4}).
		with("six", placed{41.99, -87.62, 6000, 225.3, 180.4}).
		with("seven", placed{41.99, -87.62, 7000, 225.3, 180.4})
	_, level, _ = taken.given(t, "27R", 99, vectorsAmended{})
	assert.Zero(t, level, "somebody at each of them")
}

// ual1811 was coming down on 266 for 28C with no vectors yet. Its first was 070, with
// SKW3902 coming down across it to within two miles.
func ual1811(t *testing.T) *flownOn {
	a := recordedAt(t, "28C", placed{41.996261, -87.349573, 11561, 266, 298.2}, time.Minute).
		with("skw3902", placed{42.161005, -87.484645, 12405, 140.8, 302.3}).
		with("skw5693", placed{41.993989, -87.385775, 10038, 268.6, 291.1})
	a.state.Vectoring, a.state.Assigned.AltitudeFt = nil, 6000
	a.input.Kind = contract.InputWorldChanged
	a.input.World.Ownship.VerticalSpeedFpm = -1800
	for i := range a.input.World.Tracks {
		track := &a.input.World.Tracks[i]
		track.VerticalSpeedFpm = -1800
		a.m.levels.(recordedLevels)[track.FlightID] = contract.LevelAssignment{FlightID: track.FlightID, AltitudeFt: 4000, Role: contract.RoleApproach}
	}
	return a
}

func TestAFirstVectorIntoAnotherWaitsForTheNextReport(t *testing.T) {
	first := func(a *flownOn) bool {
		_, said, err := a.m.startVectors(t.Context(), &recorder{}, a.state, a.input)
		require.NoError(t, err)
		return said
	}
	assert.False(t, first(ual1811(t)))

	alone := ual1811(t)
	alone.input.World.Tracks = nil
	assert.True(t, first(alone))

	asked := ual1811(t)
	asked.input.Kind = contract.InputPilotTranscript
	assert.True(t, first(asked), "a pilot who asked is answered")
}

// One unable to fly the approach is already down the final. It is left on it while a turn
// off it leads into somebody, no nearer the runway than the final can be joined.
func TestAnArrivalDownItsFinalIsLeftOnItWhileATurnLeadsIntoAnother(t *testing.T) {
	keeps := func(outNM float64) bool {
		threshold := ohareRunways()["28C"][0]
		own, behind := threshold.Destination(90, outNM), threshold.Destination(90, outNM+5)
		a := recordedAt(t, "28C", placed{own.LatitudeDeg, own.LongitudeDeg, 6000, 270, 210}, 0).
			with("behind", placed{behind.LatitudeDeg, behind.LongitudeDeg, 6000, 270, 210})
		a.state.Vectoring, a.state.Assigned = nil, nil
		_, _, keep := a.m.firstInstead(t.Context(), a.state, a.input, a.finalTo(t, "28C"), 90)
		return keep
	}
	assert.True(t, keeps(20))
	assert.False(t, keeps(interceptMinNM-0.5))
}

// based is what an arrival on its downwind is told where its base is due: the heading, the
// level, zero for what it has, and whether anything was said at all.
func (a *flownOn) based(t *testing.T, runway string) (heading, level int, said bool) {
	t.Helper()
	outcome, said, err := a.m.base(t.Context(), &recorder{}, a.state, a.input, a.finalTo(t, runway), *a.state.Vectoring, contract.Procedure{})
	require.NoError(t, err)
	if !said {
		return 0, 0, false
	}
	for _, element := range outcome.Transmission.Elements {
		if element.Heading != nil {
			heading = *element.Heading
		}
		if element.Altitude != nil {
			level = element.Altitude.Feet
		}
	}
	return heading, level, true
}

// ual1061 was going out beyond the last base for 28C, with nobody ahead of it, and was
// turned back in across the way of UAL1857, going out beside it at its level.
func ual1061(t *testing.T, since time.Duration) *flownOn {
	return recordedAt(t, "28C", placed{41.902788, -87.211174, 4000, 94.1, 222.8}, since).
		with("ual1857", placed{42.0106, -87.2959, 4000, 99.9, 222.8})
}

func TestABaseIntoAnotherWaitsOnAClearDownwind(t *testing.T) {
	_, _, said := ual1061(t, 92*time.Second).based(t, "28C")
	assert.False(t, said)

	alone := ual1061(t, 92*time.Second)
	alone.input.World.Tracks = nil
	heading, _, said := alone.based(t, "28C")
	assert.True(t, said)
	assert.Equal(t, 295, heading)

	// It waits three minutes from its last heading at most.
	_, _, said = ual1061(t, keptFor).based(t, "28C")
	assert.True(t, said)

	emergency := ual1061(t, 92*time.Second)
	emergency.state.Emergency = &Emergency{}
	heading, _, _ = emergency.based(t, "28C")
	assert.Equal(t, 295, heading)
}

// GJS4183 and UAL467 were both going out beyond the last base at four thousand, and each
// was turned back in. GJS4183 came within two miles of the other.
func TestABaseIntoAnotherComesWithALevel(t *testing.T) {
	heading, level, said := recordedAt(t, "28C", placed{41.9133, -87.2942, 4000, 116, 222.8}, time.Minute).
		with("ual467", placed{41.9608, -87.2756, 4000, 111, 222.8}).based(t, "28C")
	assert.True(t, said)
	assert.Equal(t, 305, heading)
	assert.Equal(t, 5000, level)
}
