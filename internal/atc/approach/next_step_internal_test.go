package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// noNextStepFor is the longest an arrival may fly on past an instruction before it is
// given another. It covers vectors that still lead to final ten minutes ahead
// (leadsWithin), and the wait to be turned back once they do not.
const noNextStepFor = 15 * time.Minute

// flownOn is an arrival to 28C that has been told something, and flies straight on
// whatever it is told, as one that has done all it was told does.
type flownOn struct {
	m     *Module
	state State
	input contract.Input
}

func ohareArrival(outNM, northNM, track, altitudeFt float64) *flownOn {
	m := ohareApproach(givenRunway{"own": "28C"})
	m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KORD", Country: "United States", LatitudeDeg: 41.9786, LongitudeDeg: -87.9048, ElevationFt: 680,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: 3, MagneticVariationKnown: true, Procedures: []contract.Procedure{ils28C}}, true, nil
	})
	threshold := ohareRunways()["28C"][0]
	at := threshold.Destination(90, outNM)
	at = at.Destination(0, northNM)
	return &flownOn{m: m,
		state: State{SchemaVersion: stateSchema, Identified: true, Facility: "KORD", Runway: "28C", FieldRunway: "28C",
			Vectoring: &Vectoring{Runway: "28C", Ident: "I28C", AltitudeFt: 4000}},
		input: contract.Input{EventID: "report", OccurredAt: time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC),
			Flight:  contract.FlightView{ID: "own", Callsign: "SKW6228", ActiveFrequencyHz: 119000000},
			Station: contract.StationView{ID: "KORD_APP", Facility: "KORD", Role: contract.RoleApproach, FrequencyHz: 119000000},
			World: contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
				AltitudeFtMSL: altitudeFt, HeadingDeg: track, GroundTrackDeg: track, GroundTrackKnown: true,
				GroundspeedKts: 210, IndicatedAirspeedKts: 210}}}}
}

// told is an assignment given now, heard and read back.
func (a *flownOn) told(assigned Assignment) {
	assigned.ID, assigned.At, assigned.Heard, assigned.ReadBack = "told", a.input.OccurredAt, true, true
	a.state.Assigned = &assigned
}

// cleared is its turn onto final and approach clearance given now, heard and read back.
func (a *flownOn) cleared() {
	a.state.Vectoring = nil
	a.state.Approach = &Clearance{ID: "told", Kind: "ils", Ident: "I28C", Runway: "28C", OffRoute: true,
		At: a.input.OccurredAt, Heard: true, ReadBack: true}
}

// nextStep is how long it flies on before it is given a heading, a circle, its
// approach or Tower, and false when it is not within noNextStepFor.
func (a *flownOn) nextStep(t *testing.T) (time.Duration, bool) {
	t.Helper()
	const every = 12 * time.Second
	for elapsed := every; elapsed <= noNextStepFor; elapsed += every {
		at := a.input.World.Ownship.Ahead(every)
		a.input.World.Ownship.LatitudeDeg, a.input.World.Ownship.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
		a.input.OccurredAt = a.input.OccurredAt.Add(every)
		a.input.World.ObservedAt = a.input.OccurredAt
		outcome, err := a.m.observe(t.Context(), a.state, a.input)
		require.NoError(t, err)
		raw := encodeState(a.state)
		for _, event := range outcome.Events {
			switch event.Kind {
			case eventApproachCleared, eventVectorsStarted, eventHandedOff:
				return elapsed, true
			case eventVectorsAmended:
				amended, err := contract.DecodeEvent[vectorsAmended](contract.RoleApproach, event)
				require.NoError(t, err)
				if !amended.PointedOut && amended.Leader == "" {
					return elapsed, true
				}
			}
			raw, err = a.m.Reduce(raw, []contract.DomainEvent{event})
			require.NoError(t, err)
		}
		a.state, err = decodeState(raw)
		require.NoError(t, err)
		a.state.Unheard = nil
		if outcome.Transmission != nil && a.state.Assigned != nil {
			a.state.Assigned.Heard, a.state.Assigned.ReadBack = true, true
		}
	}
	return 0, false
}

// onTheFinal is another arrival to 28C, five miles out and established.
func onTheFinal() contract.Track {
	at := ohareRunways()["28C"][0]
	at = at.Destination(90, 5)
	return contract.Track{ID: "ahead", FlightID: "ahead", LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: 2300,
		GroundTrackDeg: 270, GroundspeedKts: 140, Class: contract.TrackParticipant, Motion: contract.MotionMoving}
}

func TestEveryInstructionToAnArrivalIsFollowedByAnother(t *testing.T) {
	for _, busy := range []bool{false, true} {
		followedByAnother(t, busy)
	}
}

func followedByAnother(t *testing.T, busy bool) {
	t.Helper()
	for name, tell := range map[string]func(a *flownOn, track float64){
		"a downwind": func(a *flownOn, track float64) {
			a.told(Assignment{HeadingDeg: fiveDegrees(track - 3), HeadingTrueDeg: track, AltitudeFt: 4000})
		},
		"a base": func(a *flownOn, track float64) {
			a.state.Vectoring.Base = true
			a.told(Assignment{HeadingDeg: fiveDegrees(track - 3), HeadingTrueDeg: track, AltitudeFt: 4000})
		},
		"sent back out for the second time": func(a *flownOn, track float64) {
			a.state.Vectoring.Extensions = maxExtensions
			a.told(Assignment{HeadingDeg: fiveDegrees(track - 3), HeadingTrueDeg: track, AltitudeFt: 4000})
		},
		"a circle, flown": func(a *flownOn, track float64) {
			a.state.Vectoring.Base, a.state.Vectoring.Extensions, a.state.Vectoring.Orbited = true, maxExtensions, true
			a.told(Assignment{HeadingDeg: fiveDegrees(track - 3), HeadingTrueDeg: track, AltitudeFt: 4000, Orbit: true})
		},
		"a circle, rolled out on another heading": func(a *flownOn, track float64) {
			a.state.Vectoring.Base, a.state.Vectoring.Extensions, a.state.Vectoring.Orbited = true, maxExtensions, true
			a.told(Assignment{HeadingDeg: 95, HeadingTrueDeg: 90, AltitudeFt: 4000, Orbit: true})
		},
		"a circle no word came of": func(a *flownOn, track float64) {
			a.state.Vectoring.Orbited = true
			a.told(Assignment{HeadingDeg: fiveDegrees(track - 3), HeadingTrueDeg: track, AltitudeFt: 4000, Orbit: true})
			a.state.Assigned.Heard, a.state.Assigned.ReadBack = false, false
		},
		"a level and no heading": func(a *flownOn, _ float64) { a.told(Assignment{AltitudeFt: 4000}) },
		"a climb for traffic now gone": func(a *flownOn, _ float64) {
			a.state.AlertedTracks, a.state.AlertedAt, a.state.ClimbedAt = []string{"gone"}, a.input.OccurredAt, a.input.OccurredAt
			a.state.WantedFt = 4000
			a.told(Assignment{AltitudeFt: 5000})
		},
		"a turn for traffic now gone": func(a *flownOn, track float64) {
			a.state.TurnedAt, a.state.TurnsAway = a.input.OccurredAt, 1
			a.state.Vectoring.AwayAt, a.state.Vectoring.AwayFrom = a.input.OccurredAt, "gone"
			a.told(Assignment{HeadingDeg: fiveDegrees(track - 3), HeadingTrueDeg: track, AltitudeFt: 4000})
		},
		"a climb to where its final is joined": func(a *flownOn, _ float64) {
			a.input.World.Ownship.AltitudeFtMSL = 3000
			a.told(Assignment{AltitudeFt: 4000})
		},
		"a speed": func(a *flownOn, _ float64) { a.told(Assignment{AltitudeFt: 4000, SpeedKts: 180}) },
		"its heading said again": func(a *flownOn, track float64) {
			a.told(Assignment{HeadingDeg: fiveDegrees(track - 3), HeadingTrueDeg: track, AltitudeFt: 4000, Check: true})
		},
		"its approach cancelled for traffic": func(a *flownOn, _ float64) {
			a.state.Vectoring, a.state.BrokenOff = nil, true
			a.told(Assignment{AltitudeFt: 6000})
		},
		"its approach, and not flying it": func(a *flownOn, _ float64) { a.cleared() },
		"a missed approach": func(a *flownOn, _ float64) {
			a.state.Vectoring, a.state.OnMissed = nil, true
			a.told(Assignment{AltitudeFt: 4000})
		},
	} {
		if busy {
			name += ", with somebody always on the final"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, outNM := range []float64{-5, 4, 12, 20, 24} {
				for _, northNM := range []float64{-9, -4, 1, 6} {
					for track := 5.0; track < 360; track += 45 {
						a := ohareArrival(outNM, northNM, track, 4000)
						if busy {
							a.input.World.Tracks = []contract.Track{onTheFinal()}
						}
						tell(a, track)
						_, given := a.nextStep(t)
						assert.True(t, given, "%.0f out, %.0f north, flying %.0f: nothing more", outNM, northNM, track)
					}
				}
			}
		})
	}
}

// SKW6228 flew its circle at O'Hare, rolled out southbound with its final six miles behind it,
// and was told nothing more for the last twenty minutes of the recording.
func TestAnArrivalIsWorkedAgainAfterItsCircle(t *testing.T) {
	circled := func(track float64, since time.Duration) (contract.Outcome, error) {
		a := ohareArrival(19.3, -6.1, track, 7000)
		a.state.Vectoring.Base, a.state.Vectoring.Extensions, a.state.Vectoring.Orbited = true, maxExtensions, true
		a.told(Assignment{HeadingDeg: 180, HeadingTrueDeg: 180.7, AltitudeFt: 7000, Orbit: true})
		a.input.OccurredAt = a.input.OccurredAt.Add(since)
		return a.m.observe(t.Context(), a.state, a.input)
	}
	for name, c := range map[string]struct {
		track  float64
		since  time.Duration
		worked bool
	}{
		"back on its heading":                 {180.7, orbitWindow + 4*time.Second, true},
		"in the circle":                       {155, orbitWindow - 10*time.Second, false},
		"slow round the circle":               {155, orbitWindow + 10*time.Second, false},
		"not back on it when it has had time": {155, orbitWindow + turningWindow, true},
	} {
		t.Run(name, func(t *testing.T) {
			outcome, err := circled(c.track, c.since)
			require.NoError(t, err)
			if !c.worked {
				assert.Nil(t, outcome.Transmission)
				return
			}
			require.NotNil(t, outcome.Transmission, outcome.NoActionReason)
			assert.Contains(t, outcome.Transmission.Text, "heading")
			assert.NotContains(t, outcome.Transmission.Text, "three-sixty", "one circle for each time it is vectored")
		})
	}
}
