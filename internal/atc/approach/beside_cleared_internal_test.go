package approach

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// landingOrder is a field's landing order in memory. Before runs once, between a read
// and the record after it.
type landingOrder struct {
	places   []contract.LandingPlace
	revision int64
	before   func()
}

func (l *landingOrder) Landing(context.Context, string) ([]contract.LandingPlace, int64, error) {
	return slices.Clone(l.places), l.revision, nil
}

func (l *landingOrder) RecordLanding(_ context.Context, _ string, revision int64, places []contract.LandingPlace) (bool, error) {
	if before := l.before; before != nil {
		l.before = nil
		before()
	}
	if revision != l.revision {
		return false, nil
	}
	l.places, l.revision = slices.Clone(places), l.revision+1
	return true, nil
}

var landingNow = time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)

// onFinalOf is an aircraft this many miles out on the final and beside it, flying a
// true track.
func onFinalOf(t *testing.T, f final, out, left, track float64) contract.AircraftState {
	t.Helper()
	at := geo.At(f.thresholdLat, f.thresholdLon)
	at = at.Destination(f.trueCourse+180, out)
	at = at.Destination(f.trueCourse-90, left)
	aircraft := contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: 5000, HeadingDeg: track,
		GroundTrackDeg: track, GroundTrackKnown: true, GroundspeedKts: 180}
	gotOut, gotLeft := f.position(at.LatitudeDeg, at.LongitudeDeg)
	require.InDelta(t, out, gotOut, 0.1)
	require.InDelta(t, left, gotLeft, 0.1)
	return aircraft
}

func arriving(ownship contract.AircraftState, others ...contract.Track) contract.Input {
	return contract.Input{
		Kind: contract.InputWorldChanged, OccurredAt: landingNow, Flight: contract.FlightView{ID: "own", ActiveFrequencyHz: 119000000},
		Station: contract.StationView{ID: "KORD_APP_1", Facility: "KORD", FrequencyHz: 119000000},
		World:   contract.WorldView{Ownship: ownship, Tracks: others},
	}
}

func clearedLine(flight, runway string) contract.LandingPlace {
	return contract.LandingPlace{FlightID: flight, Runway: runway, StationID: "KORD_APP_2", Cleared: true,
		At: landingNow, Until: landingNow.Add(clearedStands)}
}

// One on the other side, cleared by another position, three thousand feet above and with
// as far to go. Its track does not say that it has been cleared.
func TestATurnWaitsForOneAlreadyClearedAsFarToGo(t *testing.T) {
	f := ohareFinal("27C")
	own := onFinalOf(t, f, 12, 4, f.trueCourse+90)
	seen := onFinalOf(t, f, 12, -4, f.trueCourse-90)
	other := contract.Track{ID: "participant:other", FlightID: "other", LatitudeDeg: seen.LatitudeDeg, LongitudeDeg: seen.LongitudeDeg,
		AltitudeFtMSL: 8000, GroundTrackDeg: seen.GroundTrackDeg, GroundspeedKts: 180}
	require.InDelta(t, f.ownMiles(own), f.ownMiles(trackState(other)), 1)

	lapsed := clearedLine("other", "27C")
	lapsed.Until = landingNow
	waiting := clearedLine("other", "27C")
	waiting.Cleared = false
	down := other
	down.OnGround = true
	for name, c := range map[string]struct {
		line  contract.LandingPlace
		track contract.Track
		waits bool
	}{
		"cleared to this runway": {clearedLine("other", "27C"), other, true},
		"cleared to another":     {clearedLine("other", "27R"), other, false},
		"not cleared":            {waiting, other, false},
		"lapsed":                 {lapsed, other, false},
		"landed":                 {clearedLine("other", "27C"), down, false},
		"its own line":           {clearedLine("own", "27C"), other, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := &Module{landing: &landingOrder{places: []contract.LandingPlace{c.line}}}
			assert.Equal(t, c.waits, m.besideCleared(t.Context(), arriving(own, c.track), f))
		})
	}
	assert.False(t, (&Module{}).besideCleared(t.Context(), arriving(own, other), f), "with no order to read, as before")
}

func TestAClearanceIsInTheLandingOrderWhileItStands(t *testing.T) {
	f := ohareFinal("27C")
	order := &landingOrder{places: []contract.LandingPlace{clearedLine("other", "27R")}}
	m := &Module{landing: order}
	input := arriving(onFinalOf(t, f, 12, 0, f.trueCourse))
	state := State{Approach: &Clearance{Runway: "27C"}}
	hold := func(state State, input contract.Input) {
		m.recordLanding(t.Context(), state, input, contract.Outcome{})
	}
	runways := func() map[string]string {
		found := map[string]string{}
		for _, place := range order.places {
			found[place.FlightID] = place.Runway
		}
		return found
	}

	hold(State{}, input)
	assert.Zero(t, order.revision, "nothing to write for one never cleared")
	hold(state, input)
	assert.Equal(t, map[string]string{"own": "27C", "other": "27R"}, runways())
	hold(state, input)
	assert.EqualValues(t, 1, order.revision, "not written again on every report")
	input.OccurredAt = landingNow.Add(clearedRenewed)
	hold(state, input)
	assert.EqualValues(t, 2, order.revision)

	withTower := input
	withTower.Flight.ActiveFrequencyHz = 121900000
	hold(State{}, withTower)
	assert.Contains(t, runways(), "own", "with Tower, it is still landing")
	hold(State{}, input)
	assert.Equal(t, map[string]string{"other": "27R"}, runways(), "taken back")
}

// Two positions decide on the same moment. The one that writes second looks again.
func TestTheSecondOfTwoTurnsDecidedAtOnceIsNotGiven(t *testing.T) {
	f := ohareFinal("27C")
	seen := onFinalOf(t, f, 12, -4, f.trueCourse-90)
	other := contract.Track{ID: "participant:other", FlightID: "other", LatitudeDeg: seen.LatitudeDeg, LongitudeDeg: seen.LongitudeDeg,
		AltitudeFtMSL: 5000, GroundTrackDeg: seen.GroundTrackDeg, GroundspeedKts: 180}
	input := arriving(onFinalOf(t, f, 12, 4, f.trueCourse+90), other)
	turned := func(heading int) contract.Outcome {
		rec := &recorder{}
		rec.Add(eventApproachCleared, approachCleared{Clearance: Clearance{ID: "said", Kind: string(contract.ApproachILS), Ident: "I27C", Runway: "27C", HeadingDeg: heading}})
		outcome, err := rec.Silent("cleared")
		require.NoError(t, err)
		return outcome
	}
	decide := func(outcome contract.Outcome, runway string) (contract.Outcome, *landingOrder) {
		order := &landingOrder{}
		order.before = func() { order.places, order.revision = []contract.LandingPlace{clearedLine("other", runway)}, 1 }
		m := ohareApproach(givenRunway{"own": "27C", "other": runway})
		m.landing = order
		m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) { return newOhare(t).field, true, nil })
		return m.recordLanding(t.Context(), State{}, input, outcome), order
	}

	given, order := decide(turned(300), "27C")
	assert.Empty(t, given.Events)
	assert.Equal(t, "approach_turn_waits_for_one_just_cleared", given.NoActionReason)
	assert.Len(t, order.places, 1)

	given, order = decide(turned(300), "27R")
	assert.Len(t, given.Events, 1, "one cleared to another runway is nothing to wait for")
	assert.Len(t, order.places, 2)
	given, _ = decide(turned(0), "27C")
	assert.Len(t, given.Events, 1, "already on the final")
}

// Simulated O'Hare, 27C. SKW5213 was cleared from 27 miles out by one position, and
// RPA4443 beside it half a minute later by another. They flew the final one on top of the
// other, fourteen feet apart, from eleven miles out until SKW5213 went around.
func TestATurnWaitsForOneClearedFurtherOutThanTheInterceptWindow(t *testing.T) {
	f := ohareFinal("27C")
	flying := func(latitude, longitude, track, knots float64) contract.AircraftState {
		return contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: 5000, HeadingDeg: track,
			GroundTrackDeg: track, GroundTrackKnown: true, GroundspeedKts: knots, IndicatedAirspeedKts: knots}
	}
	for before, at := range map[string][2]contract.AircraftState{
		"16 seconds before": {flying(41.869867, -87.27313, 295.6, 214.3), flying(41.948745, -87.396303, 104.6, 226.2)},
		"10 seconds before": {flying(41.872377, -87.280176, 295.6, 205.3), flying(41.946702, -87.388323, 110.7, 226.2)},
		"4 seconds before":  {flying(41.87478, -87.286922, 295.6, 196.3), flying(41.944485, -87.380423, 110.7, 226.2)},
		"2 seconds after":   {flying(41.877075, -87.293365, 295.6, 187.3), flying(41.942448, -87.37244, 105, 226.2)},
		"8 seconds after":   {flying(41.879279, -87.299554, 295.6, 183.1), flying(41.941573, -87.3641, 91.5, 226.2)},
		"14 seconds after":  {flying(41.881474, -87.305714, 295.6, 183.1), flying(41.942173, -87.355712, 78, 226.2)},
	} {
		t.Run(before, func(t *testing.T) {
			skw5213 := contract.Track{ID: "participant:a", FlightID: "a", LatitudeDeg: at[0].LatitudeDeg, LongitudeDeg: at[0].LongitudeDeg,
				AltitudeFtMSL: 5000, GroundTrackDeg: at[0].GroundTrackDeg, GroundspeedKts: at[0].GroundspeedKts}
			m := &Module{landing: &landingOrder{places: []contract.LandingPlace{clearedLine("a", "27C")}}}
			assert.True(t, m.besideCleared(t.Context(), arriving(at[1], skw5213), f))
		})
	}
}

// The same place, 27R, both beyond the intercept window. By a downwind GJS4389 had as far to
// go as UAL1660, which was cleared, and turned in where it was it had six miles less.
func TestOneAsFarToGoByEitherCountIsWaitedFor(t *testing.T) {
	f := ohareFinal("27R")
	own := contract.AircraftState{LatitudeDeg: 42.035291, LongitudeDeg: -87.260629, AltitudeFtMSL: 6000, HeadingDeg: 156.9,
		GroundTrackDeg: 156.9, GroundTrackKnown: true, GroundspeedKts: 185.9}
	ual1660 := contract.Track{ID: "participant:a", FlightID: "a", LatitudeDeg: 42.048229, LongitudeDeg: -87.255016,
		AltitudeFtMSL: 4000, GroundTrackDeg: 32.9, GroundspeedKts: 222.8}
	m := &Module{landing: &landingOrder{places: []contract.LandingPlace{clearedLine("a", "27R")}}}
	assert.True(t, m.besideCleared(t.Context(), arriving(own, ual1660), f))
	assert.False(t, (&Module{landing: &landingOrder{}}).besideCleared(t.Context(), arriving(own, ual1660), f), "nobody cleared")
}

// Simulated Denver (kden/10 and kden/12), 35R. One was cleared in the turn from its downwind,
// and the other beside it 16 seconds later while the first still flew away from the field.
// UAL2853 and SKW4710 were on one final for six minutes, 1.2 miles and 370 feet apart.
func TestATurnWaitsForOneClearedThatIsStillTurning(t *testing.T) {
	for name, at := range map[string][2]placed{
		"SKW4710, 18 seconds before": {{39.427476, -104.621489, 11345, 354.8, 251.9}, {39.493366, -104.556159, 10000, 194.2, 244.4}},
		"SKW4710, 10 seconds before": {{39.436781, -104.622590, 11611, 354.8, 253}, {39.485004, -104.560525, 10000, 210, 244.4}},
		"SKW4710, 6 seconds before":  {{39.441448, -104.623142, 11745, 354.8, 253.5}, {39.481274, -104.563832, 10000, 218.3, 244.4}},
		"SWA4569, 16 seconds before": {{39.480363, -104.506211, 10000, 272, 229.8}, {39.482060, -104.555824, 11000, 220.2, 248.3}},
		"SWA4569, 10 seconds before": {{39.480587, -104.514469, 10000, 272, 229.8}, {39.477338, -104.562305, 11000, 232.5, 248.3}},
	} {
		a := denver35R(at[0].latitude, at[0].longitude, at[0].altitudeFt, at[0].track, at[0].knots)
		f, other := a.finalTo(t, "35R"), at[1]
		track := contract.Track{ID: "participant:a", FlightID: "a", LatitudeDeg: other.latitude, LongitudeDeg: other.longitude,
			AltitudeFtMSL: other.altitudeFt, GroundTrackDeg: other.track, GroundspeedKts: other.knots}
		m := &Module{landing: &landingOrder{places: []contract.LandingPlace{clearedLine("a", "35R")}}}
		assert.True(t, m.besideCleared(t.Context(), arriving(a.input.World.Ownship, track), f), name)
	}
}

// Simulated Denver (kden/12), 35R. UAL1758 was turned in from 20 miles out in front of UAL2412,
// cleared a minute before and 4.2 miles further from the runway. Its turn took a minute, and
// they flew the final 2.3 miles apart until UAL2412 went around.
func TestATurnWaitsWhereOneClearedWillBeTooCloseOnceItIsFlown(t *testing.T) {
	ual1758 := denver35R(39.501122, -104.576606, 10000, 241.4, 244.4)
	f := ual1758.finalTo(t, "35R")
	ual2412 := contract.Track{ID: "participant:a", FlightID: "a", LatitudeDeg: 39.429177, LongitudeDeg: -104.694180,
		AltitudeFtMSL: 10000, GroundTrackDeg: 327.9, GroundspeedKts: 197.8}
	m := &Module{landing: &landingOrder{places: []contract.LandingPlace{clearedLine("a", "35R")}}}
	assert.True(t, m.besideCleared(t.Context(), arriving(ual1758.input.World.Ownship, ual2412), f))

	ual2412.LatitudeDeg -= 3.0 / 60
	assert.False(t, m.besideCleared(t.Context(), arriving(ual1758.input.World.Ownship, ual2412), f), "three miles further back there is room")
}
