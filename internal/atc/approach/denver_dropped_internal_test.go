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

// Denver as it is published, as far as these arrivals need it.
var denverFixes = map[string]geo.Point{
	"FUZZZ": geo.At(39.875022, -104.358636), "GRASP": geo.At(39.876361, -104.507317),
	"RNOLD": geo.At(39.655533, -104.698850), "WINTR": geo.At(39.766900, -104.697569),
	"THINN": geo.At(38.844356, -102.257458), "ININN": geo.At(38.980242, -102.884986), "CLASH": geo.At(39.286353, -103.698917),
	"EVRLY": geo.At(39.441683, -103.993242), "RECRD": geo.At(39.431900, -104.272811), "ROCCS": geo.At(39.423156, -104.518403),
	"EBBLR": geo.At(39.420236, -104.623228),
}

var clash5 = contract.Procedure{
	Kind: contract.ProcedureSTAR, Ident: "CLASH5", AllRunways: true, Transitions: []string{"OATHE"},
	Segments: []contract.ProcedureSegment{
		{Kind: contract.SegmentEnroute, Transition: "OATHE", Legs: []contract.ProcedureLeg{
			{Fix: "THINN", Path: "IF"}, {Fix: "ININN", Path: "TF"}, {Fix: "CLASH", Path: "TF"}}},
		{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
			{Fix: "CLASH", Path: "IF"}, {Fix: "EVRLY", Path: "TF"}, {Fix: "RECRD", Path: "TF"},
			{Fix: "ROCCS", Path: "TF"}, {Fix: "EBBLR", Path: "TF"}}},
	},
}

func denverILS(ident, runway, intermediate, final string, course int) contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureApproach, Ident: ident, Approach: contract.ApproachILS, Runways: []string{runway},
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: intermediate, Path: "IF", AltitudeFt: 9000, AltitudeRule: "@"},
			{Fix: final, Path: "CF", CourseDeg: course, AltitudeFt: 7000, AltitudeRule: "@"},
			{Fix: "RW" + runway, Path: "CF", CourseDeg: course, AltitudeFt: 5349, AltitudeRule: "@"},
		}}},
	}
}

// denverArrival is an arrival into Denver, flying where the recording has it.
func denverArrival(runway string, latitude, longitude, altitudeFt, track, knots float64) *flownOn {
	end := func(ident string, at geo.Point) contract.RunwayEnd {
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
	}
	surface := contract.Surface{AirportID: "KDEN", Runways: []contract.Runway{
		{Ends: []contract.RunwayEnd{end("26", geo.At(39.877246, -104.619503)), end("08", geo.At(39.877559, -104.662241))}},
		{Ends: []contract.RunwayEnd{end("34L", geo.At(39.851889, -104.696600)), end("16R", geo.At(39.895801, -104.696097))}},
	}}
	m := New(Dependencies{Field: givenRunway{"own": runway}, Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return surface, true, nil
	})})
	m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KDEN", Country: "United States", LatitudeDeg: 39.8617, LongitudeDeg: -104.6732, ElevationFt: 5434,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: -8, MagneticVariationKnown: true, Procedures: []contract.Procedure{
				denverILS("I26", "26", "FUZZZ", "GRASP", 263), denverILS("I34L", "34L", "RNOLD", "WINTR", 353), clash5}}, true, nil
	})
	m.fixes = contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		at, found := denverFixes[ident]
		return contract.Fix{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, found, nil
	})
	at := time.Date(2026, 12, 28, 7, 50, 55, 0, time.UTC)
	return &flownOn{m: m,
		state: State{SchemaVersion: stateSchema, Identified: true, AltimeterGiven: true, Facility: "KDEN", Runway: runway, FieldRunway: runway,
			HandedArrival: "CLASH5", HandedArrivalAt: "KDEN"},
		input: contract.Input{EventID: "report", OccurredAt: at,
			Flight:  contract.FlightView{ID: "own", Callsign: "SWA2896", ActiveFrequencyHz: 119300000},
			Station: contract.StationView{ID: "KDEN_APP", Facility: "KDEN", Role: contract.RoleApproach, FrequencyHz: 119300000},
			World: contract.WorldView{ObservedAt: at, Ownship: contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude,
				AltitudeFtMSL: altitudeFt, HeadingDeg: track, GroundTrackDeg: track, GroundTrackKnown: true,
				GroundspeedKts: knots, IndicatedAirspeedKts: knots}}}}
}

// decides records something said of this position's own accord, not heard yet.
func (a *flownOn) decides(t *testing.T, id string, after time.Duration, assigned Assignment, also ...contract.DomainEvent) *contract.Transmission {
	t.Helper()
	at := a.input.OccurredAt.Add(after)
	assigned.ID, assigned.At = id, at
	input := a.input
	input.OccurredAt = at
	outcome, err := perishable(a.state, input, contract.Outcome{
		Events:       append([]contract.DomainEvent{event(t, eventAltitudeIssued, altitudeIssued{Assignment: assigned})}, also...),
		Transmission: &contract.Transmission{ID: id, Category: contract.CategoryInstruction},
	})
	require.NoError(t, err)
	reduced, err := a.m.Reduce(encodeState(a.state), outcome.Events)
	require.NoError(t, err)
	a.state, err = decodeState(reduced)
	require.NoError(t, err)
	return outcome.Transmission
}

func (a *flownOn) hears(t *testing.T, id string, after time.Duration) {
	t.Helper()
	require.NoError(t, a.state.apply(event(t, eventDeliveryRecorded,
		deliveryRecorded{TransmissionID: id, Delivered: true, At: a.input.OccurredAt.Add(after)})))
	require.NoError(t, a.state.apply(event(t, eventTransmissionConfirmed, transmissionConfirmed{ID: id})))
}

// swa2896 is SWA2896 at a simulated Denver, 24.7 miles out at 450 knots, when it was
// given its base, 10,000 and 210 knots in one call. That call was never said, nor the
// turn given 92 seconds later, before word of the first had come.
func swa2896(t *testing.T) *flownOn {
	t.Helper()
	a := denverArrival("26", 40.04858, -104.194522, 16330, 208.9, 450)
	a.told(Assignment{AltitudeFt: 11000})
	a.state.FieldRunway = "26"
	a.decides(t, "base", 0, Assignment{AltitudeFt: 10000, HeadingDeg: 175, HeadingTrueDeg: 183, Turn: contract.TurnLeft, SpeedKts: 210},
		event(t, eventVectorsStarted, vectorsStarted{Vectoring: Vectoring{Runway: "26", Ident: "I26", AltitudeFt: 9000, Visual: true, Base: true}}))
	require.Equal(t, 210, a.state.SpeedKts)
	return a
}

func TestWhatOnlyADroppedCallAssignedIsTakenBackUnderANewerOne(t *testing.T) {
	a := swa2896(t)
	a.decides(t, "turn", 92*time.Second, Assignment{AltitudeFt: 9000, HeadingDeg: 30, HeadingTrueDeg: 35, Turn: contract.TurnRight},
		event(t, eventVectorsAmended, vectorsAmended{Again: true}))

	a.state = dropped(t, a.state, "base")
	assert.Zero(t, a.state.SpeedKts, "210 was never said")
	assert.Equal(t, 9000, a.state.Assigned.AltitudeFt, "said with the turn")
	assert.Equal(t, 30, a.state.Assigned.HeadingDeg)

	a.decides(t, "level", 148*time.Second, Assignment{AltitudeFt: 10000})
	a.state = dropped(t, a.state, "turn")
	a.hears(t, "level", 170*time.Second)
	assert.Zero(t, a.state.SpeedKts)
	assert.Equal(t, 10000, a.state.Assigned.AltitudeFt, "said, and heard")
	assert.Nil(t, a.state.Vectoring, "no vector of the two was heard")
}

// Taken back in its turn, the second call goes back to what was heard before both.
func TestALaterDroppedCallDoesNotPutAnEarlierOneBack(t *testing.T) {
	a := swa2896(t)
	a.decides(t, "turn", 92*time.Second, Assignment{AltitudeFt: 9000, HeadingDeg: 30, HeadingTrueDeg: 35, Turn: contract.TurnRight})
	a.state = dropped(t, a.state, "base")
	a.state = dropped(t, a.state, "turn")
	require.NotNil(t, a.state.Assigned)
	assert.Equal(t, "told", a.state.Assigned.ID)
	assert.Equal(t, 11000, a.state.Assigned.AltitudeFt)
	assert.Zero(t, a.state.SpeedKts)
	assert.Nil(t, a.state.Vectoring)
}

// UAL1450 had heard 9,000. "Turn right heading one seven five, descend and maintain one
// zero thousand" was dropped after the next heading, which carried 10,000 on, was given.
func TestALevelCarriedOnFromADroppedCallIsTakenBack(t *testing.T) {
	for name, c := range map[string]struct {
		next Assignment
		want int
	}{
		"carried on":      {Assignment{AltitudeFt: 10000, LevelKept: true, HeadingDeg: 185, HeadingTrueDeg: 193, Turn: contract.TurnRight}, 9000},
		"said once again": {Assignment{AltitudeFt: 10000, HeadingDeg: 185, HeadingTrueDeg: 193, Turn: contract.TurnRight}, 10000},
	} {
		t.Run(name, func(t *testing.T) {
			a := denverArrival("26", 39.6, -104.42, 9500, 320, 250)
			a.told(Assignment{AltitudeFt: 9000})
			a.decides(t, "first", 18*time.Second, Assignment{AltitudeFt: 10000, HeadingDeg: 175, HeadingTrueDeg: 183, Turn: contract.TurnRight})
			a.decides(t, "next", 108*time.Second, c.next)
			a.state = dropped(t, a.state, "first")
			assert.Equal(t, c.want, a.state.Assigned.AltitudeFt)
			assert.Equal(t, 185, a.state.Assigned.HeadingDeg)
		})
	}
}

// "Resume normal speed" never said leaves the speed in force. One ended by a newer call
// stays ended.
func TestASpeedNeverEndedStands(t *testing.T) {
	a := denverArrival("26", 39.6, -104.42, 9500, 320, 210)
	a.told(Assignment{AltitudeFt: 9000})
	a.state.SpeedKts, a.state.SpeedAt = 210, a.input.OccurredAt.Add(-time.Minute)
	resumed := *a
	a.decides(t, "resume", 0, Assignment{AltitudeFt: 9000, LevelKept: true, SpeedResumed: true})
	a.decides(t, "level", 80*time.Second, Assignment{AltitudeFt: 10000})
	a.state = dropped(t, a.state, "resume")
	assert.Equal(t, 210, a.state.SpeedKts)

	resumed.decides(t, "level", 0, Assignment{AltitudeFt: 10000})
	resumed.decides(t, "resume", 80*time.Second, Assignment{AltitudeFt: 10000, LevelKept: true, SpeedResumed: true})
	resumed.state = dropped(t, resumed.state, "level")
	assert.Zero(t, resumed.state.SpeedKts)
}

// The dropped speed is given again: SWA2896 flew at 450 knots for 37 minutes.
func TestASpeedNeverHeardIsGivenAgain(t *testing.T) {
	a := swa2896(t)
	a.decides(t, "turn", 92*time.Second, Assignment{AltitudeFt: 9000, HeadingDeg: 30, HeadingTrueDeg: 35, Turn: contract.TurnRight},
		event(t, eventVectorsAmended, vectorsAmended{Again: true}))
	a.state = dropped(t, a.state, "base")
	a.hears(t, "turn", 125*time.Second)

	// On the heading it heard, down at 9,000 and still fast.
	flying := denverArrival("26", 39.930537, -104.440596, 9000, 35, 450)
	flying.state, flying.input.OccurredAt = a.state, a.input.OccurredAt.Add(4*time.Minute)
	flying.state.Vectoring = &Vectoring{Runway: "26", Ident: "I26", AltitudeFt: 9000, Visual: true}
	rec := &recorder{}
	outcome, said, err := flying.m.slowDown(t.Context(), rec, flying.state, flying.input)
	require.NoError(t, err)
	require.True(t, said)
	assert.Contains(t, outcome.Transmission.Text, "reduce speed to")
}

// ual1475 is UAL1475 at a simulated Denver, level at 11,000 on 197 degrees past its base,
// 29 miles south of the field.
func ual1475() *flownOn {
	a := denverArrival("26", 39.3806, -104.5893, 11000, 197, 210)
	a.told(Assignment{AltitudeFt: 11000})
	return a
}

// Its base was decided ten times in 20 minutes and never said. The report that one was
// dropped came after the next had been decided, and each went to the back of a line longer
// than its minute. The times are the recorded ones.
func TestAnInstructionKeepsThePlaceOfOneStillInLine(t *testing.T) {
	a := ual1475()
	base := func(heading int) Assignment {
		return Assignment{AltitudeFt: 10000, HeadingDeg: heading, HeadingTrueDeg: float64(heading + 8), Turn: contract.TurnRight}
	}
	first := a.decides(t, "first", 0, base(325))
	assert.True(t, first.OwedSince.IsZero())

	began, last := a.input.OccurredAt, a.input.OccurredAt
	for i, after := range []time.Duration{92 * time.Second, 182 * time.Second, 264 * time.Second} {
		next := a.decides(t, "next"+string(rune('0'+i)), after, base(335+10*i))
		assert.True(t, next.OwedSince.After(last), "behind the one before it, which would be said first")
		assert.WithinDuration(t, began, next.OwedSince, time.Second, "and ahead of everybody who came later")
		assert.Equal(t, a.input.OccurredAt.Add(after+vectoredFor), next.StaleAt, "it is right for no longer than before")
		last = next.OwedSince
	}

	// Word of them comes late, and takes nothing from the one after.
	a.state = dropped(t, dropped(t, dropped(t, dropped(t, a.state, "first"), "next0"), "next1"), "next2")
	again := a.decides(t, "again", 300*time.Second, base(325))
	assert.WithinDuration(t, began, again.OwedSince, time.Second)

	a.hears(t, "again", 310*time.Second)
	assert.True(t, a.decides(t, "level", 400*time.Second, Assignment{AltitudeFt: 9000}).OwedSince.IsZero(), "it was heard")
}

// One that may still be said is not given up on, and what follows it takes its own turn.
func TestAnInstructionTakesItsOwnTurnBehindOneThatMayStillBeSaid(t *testing.T) {
	a := ual1475()
	a.decides(t, "turn", 0, Assignment{AltitudeFt: 11000, HeadingDeg: 285, HeadingTrueDeg: 293, Turn: contract.TurnRight})
	assert.True(t, a.decides(t, "level", 40*time.Second, Assignment{AltitudeFt: 10000}).OwedSince.IsZero())
}
