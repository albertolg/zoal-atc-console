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

// levelPair is two arrivals into Washington, 30 miles out and nine apart, level
// at 5,000 feet and converging, neither cleared for its approach.
type levelPair struct {
	levels recordedLevels
	at     time.Time
	// stations is who works each, and states each one's record.
	stations [2]string
	states   [2]State
	others   []contract.Track
	// feet is the level both are at.
	feet     int
	outNM    float64
	theirSky bool
	// away is both flying away from the field, side by side.
	away bool
	// alone is the other out of the picture.
	alone bool
}

func newLevelPair() *levelPair {
	p := &levelPair{levels: recordedLevels{}, at: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
		stations: [2]string{"KDCA_APP", "KDCA_APP"}, outNM: 30, feet: 5000}
	for i := range p.states {
		p.states[i] = State{SchemaVersion: stateSchema, Facility: "KDCA", Identified: true, Runway: "19",
			Assigned:  &Assignment{ID: "last", AltitudeFt: 5000, At: p.at.Add(-10 * time.Minute), Heard: true, ReadBack: true},
			Vectoring: &Vectoring{Runway: "19", Ident: rnavY19.Ident}}
	}
	return p
}

func (p *levelPair) id(i int) string { return []string{"ai:N101", "ai:N102"}[i] }

// track is one of the pair as the other's controller sees it.
func (p *levelPair) track(i int) contract.Track {
	field := geo.At(38.8521, -77.0377)
	from := field.Ahead(330, p.outNM*60, time.Minute)
	side, heading := 240.0, 105.0
	if i == 1 {
		side, heading = 60, 195
	}
	if p.away {
		heading = 330
	}
	at := from.Ahead(side, 4.5*60, time.Minute)
	return contract.Track{ID: p.id(i), FlightID: p.id(i), Callsign: p.id(i)[3:], LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
		AltitudeFtMSL: float64(p.feet), GroundTrackDeg: heading, GroundspeedKts: 210, AircraftType: "E75L",
		Class: contract.TrackParticipant, Motion: contract.MotionMoving}
}

// observed is what is said to one of the pair, and its record after.
func (p *levelPair) observed(t *testing.T, i int) (*contract.Transmission, State) {
	t.Helper()
	field := contract.Airport{ICAO: "KDCA", Country: "United States", LatitudeDeg: 38.8521, LongitudeDeg: -77.0377, ElevationFt: 15,
		TransitionAltitudeFt: 18000, MagneticVariationDeg: -11, MagneticVariationKnown: true, Procedures: []contract.Procedure{rnavY19}}
	m := New(Dependencies{
		Levels: p.levels, Fixes: dcaFixes(),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) { return field, true, nil }),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "KDCA", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{kdca01, kdca19}}}}, true, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, _, _, feet float64) ([]contract.StationView, error) {
			if p.theirSky && feet > 5000 {
				return []contract.StationView{{ID: "KZDC_CTR", Facility: "KZDC", Role: contract.RoleCenter}}, nil
			}
			return []contract.StationView{{ID: "KDCA_APP", Facility: "KDCA", Role: contract.RoleApproach}}, nil
		}),
	})
	for j := range p.states {
		if _, given := p.levels[p.id(j)]; !given {
			p.levels[p.id(j)] = contract.LevelAssignment{FlightID: p.id(j), AltitudeFt: p.feet, Role: contract.RoleApproach, Station: p.stations[j]}
		}
	}
	own := p.track(i)
	input := contract.Input{EventID: "report", OccurredAt: p.at, Flight: contract.FlightView{ID: p.id(i), Callsign: own.Callsign, ActiveFrequencyHz: 119850000}}
	input.Station = contract.StationView{ID: p.stations[i], Facility: "KDCA", Role: contract.RoleApproach, FrequencyHz: 119850000}
	input.World.Ownship = contract.AircraftState{LatitudeDeg: own.LatitudeDeg, LongitudeDeg: own.LongitudeDeg, AltitudeFtMSL: own.AltitudeFtMSL,
		HeadingDeg: own.GroundTrackDeg, GroundTrackDeg: own.GroundTrackDeg, GroundTrackKnown: true, GroundspeedKts: 210, IndicatedAirspeedKts: 210}
	if !p.alone {
		input.World.Tracks = append([]contract.Track{p.track(1 - i)}, p.others...)
	}

	outcome, err := m.observe(context.Background(), p.states[i], input)
	require.NoError(t, err)
	outcome, err = perishable(p.states[i], input, outcome)
	require.NoError(t, err)
	after, err := m.Reduce(encodeState(p.states[i]), outcome.Events)
	require.NoError(t, err)
	state, err := decodeState(after)
	require.NoError(t, err)
	return outcome.Transmission, state
}

// climbs is which of the pair are climbed, each decided without the other's
// decision being known, as on two consoles at once.
func (p *levelPair) climbs(t *testing.T) []string {
	t.Helper()
	var out []string
	for i := range p.states {
		_, state := p.observed(t, i)
		if state.Assigned != nil && state.Assigned.AltitudeFt > 5000 {
			assert.Equal(t, 6000, state.Assigned.AltitudeFt)
			out = append(out, p.id(i))
		}
	}
	return out
}

// At a simulated O'Hare Approach foresaw 192 of 235 losses between arrivals and
// gave no level in 183: two aircraft level with each other were only ever
// offered a descent, which is never given. One of the two is climbed.
func TestOneOfTwoLevelArrivalsIsClimbed(t *testing.T) {
	p := newLevelPair()
	assert.Equal(t, []string{"ai:N102"}, p.climbs(t))

	said, state := p.observed(t, 1)
	require.NotNil(t, said)
	assert.Regexp(t, `^N102, traffic, .+, five thousand, E75L, climb and maintain six thousand\.$`, said.Text)
	assert.Equal(t, contract.CategoryInstruction, said.Category)
	assert.True(t, said.Separates, "it goes ahead of routine calls")
	assert.Equal(t, p.at.Add(calledFor), said.StaleAt, "not said late, into whoever has come to 6,000 since")
	assert.Equal(t, 5000, state.WantedFt, "its own level is owed")
	assert.Equal(t, p.at, state.ClimbedAt)
}

// Whichever positions work them, two askings never climb both.
func TestTwoPositionsNeverBothClimbTheirs(t *testing.T) {
	for _, stations := range [][2]string{{"KDCA_APP", "KDCA_APP_2"}, {"KDCA_APP_2", "KDCA_APP"}, {"KDCA_APP", "KIAD_APP"}} {
		p := newLevelPair()
		p.stations = stations
		assert.Equal(t, []string{"ai:N102"}, p.climbs(t), stations)
	}
}

// Where the climb is not safe, or the aircraft could not be brought down again
// for its base, nothing new is given, and never to the other of the two instead.
func TestAClimbForLevelTrafficThatIsNotGiven(t *testing.T) {
	near := func(outNM, feet, fpm float64) contract.Track {
		field := geo.At(38.8521, -77.0377)
		at := field.Ahead(330, outNM*60, time.Minute)
		return contract.Track{ID: "ai:N200", FlightID: "ai:N200", Callsign: "N200", LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
			AltitudeFtMSL: feet, VerticalSpeedFpm: fpm, GroundTrackDeg: 330, GroundspeedKts: 210,
			Class: contract.TrackParticipant, Motion: contract.MotionMoving}
	}
	for name, change := range map[string]func(*levelPair){
		"6,000 is taken":           func(p *levelPair) { p.others = []contract.Track{near(33, 6000, 0)} },
		"one is coming down to it": func(p *levelPair) { p.others = []contract.Track{near(33, 8500, -1500)} },
		"it is cleared for the approach": func(p *levelPair) {
			p.states[1].Approach = &Clearance{ID: "cleared", Kind: string(rnavY19.Approach), Ident: rnavY19.Ident, Runway: "19", Heard: true, ReadBack: true}
			p.states[1].Vectoring = nil
		},
		"6,000 is another's airspace": func(p *levelPair) { p.theirSky = true },
		"it is close to its base":     func(p *levelPair) { p.outNM = 9 },
		"it is in distress":           func(p *levelPair) { p.states[1].Emergency = &Emergency{} },
		"it is owed a lower level":    func(p *levelPair) { p.states[1].WantedFt = 4000 },
		"it was climbed just before":  func(p *levelPair) { p.states[1].ClimbedAt = p.at.Add(-3 * time.Minute) },
		"another position's level": func(p *levelPair) {
			p.levels["ai:N102"] = contract.LevelAssignment{FlightID: "ai:N102", AltitudeFt: 5000, Station: "KZDC_CTR"}
		},
		"its last turn is still to be said": func(p *levelPair) {
			p.states[1].Assigned = &Assignment{ID: "turn", AltitudeFt: 5000, HeadingDeg: 200, HeadingTrueDeg: 189, At: p.at.Add(-20 * time.Second)}
			p.states[1].Unheard = []radarDecision{{ID: "turn", At: p.at.Add(-20 * time.Second), Instructs: true}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newLevelPair()
			change(p)
			assert.Empty(t, p.climbs(t))
		})
	}
}

// A level said after a heading leaves no heading on the arrival's record. One
// flying away from its final after it is turned again all the same.
func TestAnArrivalClimbedAndBroughtDownIsStillTurnedAgain(t *testing.T) {
	p := newLevelPair()
	p.away, p.states[1].Vectoring.Base = true, true
	_, state := p.observed(t, 1)
	require.NotNil(t, state.Assigned)
	assert.NotZero(t, state.Assigned.HeadingDeg)
}

// at1700 is the pair level at 1,700 feet.
func (p *levelPair) at1700() *levelPair {
	p.feet = 1700
	for i := range p.states {
		p.states[i].Assigned.AltitudeFt = p.feet
	}
	return p
}

// Both below the altitude their final is joined at, 2,700 feet, and one of them
// about to be climbed for the other: the other is not climbed to the join in the
// same moment (climbToJoin), which would put both at one level again.
func TestAnArrivalBelowTheJoinWaitsWhileTheOtherIsClimbed(t *testing.T) {
	p := newLevelPair().at1700()
	// Called a while ago, so there is nothing left to say about the traffic.
	p.states[0].AlertedTracks, p.states[0].CalledTracks = []string{p.id(1)}, []string{p.id(1)}
	p.states[0].AlertedAt = p.at.Add(-2 * time.Minute)

	_, first := p.observed(t, 0)
	assert.Equal(t, 1700, first.Assigned.AltitudeFt)
	_, second := p.observed(t, 1)
	assert.Equal(t, 3000, second.Assigned.AltitudeFt)

	// With the other gone it is climbed to the join.
	p.alone = true
	_, first = p.observed(t, 0)
	assert.Equal(t, 2700, first.Assigned.AltitudeFt)
}

// One climbed from below the join is brought back down to the join, not to the
// level it left, and stays there: the two rules do not send it up and down.
func TestAnArrivalClimbedFromBelowTheJoinComesDownToTheJoin(t *testing.T) {
	p := newLevelPair().at1700()
	_, state := p.observed(t, 1)
	require.Equal(t, 3000, state.Assigned.AltitudeFt)
	require.Equal(t, 2700, state.WantedFt)

	var levels []int
	p.away, p.states[1] = true, state
	for range 20 {
		p.at = p.at.Add(30 * time.Second)
		before := p.states[1].Assigned
		before.Heard, before.ReadBack = true, true
		p.feet = before.AltitudeFt
		p.levels[p.id(1)] = contract.LevelAssignment{FlightID: p.id(1), AltitudeFt: p.feet, Station: p.stations[1]}
		// The traffic stays at the level it had, well clear.
		p.levels[p.id(0)] = contract.LevelAssignment{FlightID: p.id(0), AltitudeFt: 9000, Station: p.stations[0]}
		_, p.states[1] = p.observed(t, 1)
		if after := p.states[1].Assigned; after.AltitudeFt > 0 && after.AltitudeFt != p.feet {
			levels = append(levels, after.AltitudeFt)
		}
		if p.states[1].Assigned.AltitudeFt == 0 {
			p.states[1].Assigned.AltitudeFt = p.feet
		}
	}
	assert.Equal(t, []int{2700}, levels)
}
