package approach

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// turnPair is two arrivals at a simulated O'Hare, both at 4,000 feet, on vectors for 28C
// and not cleared. Each was climbed for the other a minute ago, so no level is left to
// give.
type turnPair struct {
	flown [2]*flownOn
}

func (p *turnPair) id(i int) string { return []string{"ai:N101", "ai:N102"}[i] }

// newTurnPair places the two in miles out along 28C's final and north of it, and on a track.
func newTurnPair(first, second [3]float64) *turnPair {
	p := &turnPair{}
	for i, place := range [][3]float64{first, second} {
		a := ohareArrival(place[0], place[1], place[2], 4000)
		a.input.Flight.ID, a.input.Flight.Callsign = p.id(i), p.id(i)[3:]
		a.told(Assignment{AltitudeFt: 4000})
		a.state.Assigned.At = a.input.OccurredAt.Add(-10 * time.Minute)
		a.state.ClimbedAt = a.input.OccurredAt.Add(-time.Minute)
		levels := recordedLevels{}
		for j := range p.flown {
			levels[p.id(j)] = contract.LevelAssignment{FlightID: p.id(j), AltitudeFt: 4000, Role: contract.RoleApproach, Station: "KORD_APP"}
		}
		a.m.levels = levels
		p.flown[i] = a
	}
	p.see()
	return p
}

// convergingPair is the two eight miles north of the final and six miles apart, closing.
func convergingPair() *turnPair {
	return newTurnPair([3]float64{14, 8, 45}, [3]float64{20, 8, 315})
}

// see puts each in the other's picture where it is now, keeping anybody else there.
func (p *turnPair) see() {
	for i, a := range p.flown {
		other := p.flown[1-i].input.World.Ownship
		track := contract.Track{ID: p.id(1 - i), FlightID: p.id(1 - i), Callsign: p.id(1 - i)[3:], LatitudeDeg: other.LatitudeDeg, LongitudeDeg: other.LongitudeDeg,
			AltitudeFtMSL: other.AltitudeFtMSL, GroundTrackDeg: other.HeadingDeg, GroundspeedKts: other.GroundspeedKts, AircraftType: "E75L",
			Class: contract.TrackParticipant, Motion: contract.MotionMoving}
		if len(a.input.World.Tracks) == 0 {
			a.input.World.Tracks = []contract.Track{track}
		}
		a.input.World.Tracks[0] = track
	}
}

// observed is what is said to one of the pair, and its record after.
func (p *turnPair) observed(t *testing.T, i int) (*contract.Transmission, State) {
	t.Helper()
	a := p.flown[i]
	outcome, err := a.m.observe(t.Context(), a.state, a.input)
	require.NoError(t, err)
	outcome, err = perishable(a.state, a.input, outcome)
	require.NoError(t, err)
	raw, err := a.m.Reduce(encodeState(a.state), outcome.Events)
	require.NoError(t, err)
	state, err := decodeState(raw)
	require.NoError(t, err)
	return outcome.Transmission, state
}

// turned is which of the pair are turned, each decided without the other's decision
// being known, as on two consoles at once.
func (p *turnPair) turned(t *testing.T) []string {
	t.Helper()
	var out []string
	for i := range p.flown {
		if _, state := p.observed(t, i); state.TurnsAway > p.flown[i].state.TurnsAway {
			out = append(out, p.id(i))
		}
	}
	return out
}

// At a simulated O'Hare RPA3448 and UAL1113 were foreseen a minute ahead, had no level
// left to be given, and passed 0.18 miles apart at one level. One of the two is turned.
func TestOneOfTwoArrivalsIsTurnedWhereNoLevelIsLeft(t *testing.T) {
	p := convergingPair()
	assert.Equal(t, []string{"ai:N102"}, p.turned(t))

	said, state := p.observed(t, 1)
	require.NotNil(t, said)
	assert.Equal(t, "N102, traffic, eleven o'clock, six miles, four thousand, E75L, turn right heading zero five zero.", said.Text)
	assert.Equal(t, contract.CategoryInstruction, said.Category)
	assert.True(t, said.Separates, "it goes ahead of routine calls")
	assert.True(t, said.RequiresReadback)
	now := p.flown[1].input.OccurredAt
	assert.Equal(t, now.Add(calledFor), said.StaleAt, "clear of where they are now, not later")
	assert.Equal(t, "ai:N101", state.Vectoring.AwayFrom)
	assert.Equal(t, 4000, state.Assigned.AltitudeFt, "it keeps its level")
}

func TestATurnForTrafficInThePilotsLanguage(t *testing.T) {
	for language, words := range map[contract.Language]string{
		contract.LanguageSpanish: "N102, tránsito, a las once, seis millas, cuatro mil, E75L, vire a la derecha rumbo cero cinco cero.",
		contract.LanguageFrench:  "N102, trafic, à onze heures, six nautiques, quatre mille, E75L, tournez à droite cap zéro cinq zéro.",
		contract.LanguageItalian: "N102, traffico, a ore undici, sei miglia, quattromila, E75L, virate a destra prua zero cinque zero.",
	} {
		p := convergingPair()
		p.flown[1].input.Flight.Language = language
		said, _ := p.observed(t, 1)
		require.NotNil(t, said)
		assert.Equal(t, words, said.Spoken, language)
	}
}

// A level is still given first.
func TestALevelIsGivenBeforeATurn(t *testing.T) {
	p := newTurnPair([3]float64{24, 18, 45}, [3]float64{30, 18, 315})
	p.flown[1].m.covering = contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
		return []contract.StationView{{ID: "KORD_APP", Facility: "KORD", Role: contract.RoleApproach}}, nil
	})
	require.Equal(t, []string{"ai:N102"}, p.turned(t))
	p.flown[1].state.ClimbedAt = time.Time{}
	said, state := p.observed(t, 1)
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "climb and maintain five thousand")
	assert.Zero(t, state.TurnsAway)
}

// Wherever a third aircraft is, a safety alert or a level for it is said just as it is to
// an arrival that is not turned: the turn for the second waits.
func TestATurnForTrafficDelaysNoAlertAndNoLevel(t *testing.T) {
	compared := 0
	for _, alertedToo := range []bool{true, false} {
		for bearing := 0.0; bearing < 360; bearing += 15 {
			for _, miles := range []float64{2, 4, 5, 6} {
				for heading := 0.0; heading < 360; heading += 30 {
					for _, feet := range []float64{3600, 4000, 4700} {
						said := func(turns uint8) *contract.Transmission {
							p := convergingPair()
							own := p.flown[1]
							own.state.TurnsAway = turns
							// Called a while ago.
							own.state.CalledTracks = []string{p.id(0)}
							if alertedToo {
								own.state.AlertedTracks = own.state.CalledTracks
							}
							at := own.input.World.Ownship.Position()
							at = at.Destination(bearing, miles)
							own.input.World.Tracks = append(own.input.World.Tracks, contract.Track{ID: "third", FlightID: "ai:N050", LatitudeDeg: at.LatitudeDeg,
								LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: feet, GroundTrackDeg: heading, GroundspeedKts: 210,
								Class: contract.TrackParticipant, Motion: contract.MotionMoving})
							words, _ := p.observed(t, 1)
							return words
						}
						want := said(mostTurnsAway)
						if want == nil || want.Category != contract.CategorySafetyAlert && !want.Separates {
							continue
						}
						compared++
						got := said(0)
						require.NotNil(t, got)
						require.Equal(t, want.Text, got.Text, "a third %.0f miles off at %.0f, %.0f feet, flying %.0f", miles, bearing, feet, heading)
					}
				}
			}
		}
	}
	assert.Greater(t, compared, 200)
}

// Where the one to turn may not be, neither is, and the traffic is called as before.
func TestATurnForTrafficThatIsNotGiven(t *testing.T) {
	for name, change := range map[string]func(p *turnPair, own *flownOn){
		"cleared for the approach": func(_ *turnPair, own *flownOn) { own.cleared() },
		"turned two minutes ago":   func(_ *turnPair, own *flownOn) { own.state.TurnedAt = own.input.OccurredAt.Add(-2 * time.Minute) },
		"turned often enough":      func(_ *turnPair, own *flownOn) { own.state.TurnsAway = mostTurnsAway },
		"just off a final":         func(_ *turnPair, own *flownOn) { own.state.LeftFinalAt = own.input.OccurredAt.Add(-time.Minute) },
		"in distress":              func(_ *turnPair, own *flownOn) { own.state.Emergency = &Emergency{} },
		"its last turn is still to be said": func(_ *turnPair, own *flownOn) {
			own.state.Assigned.ID, own.state.Assigned.Heard, own.state.Assigned.ReadBack = "turn", false, false
			own.state.Assigned.HeadingDeg, own.state.Assigned.At = 320, own.input.OccurredAt.Add(-20*time.Second)
			own.state.Unheard = []radarDecision{{ID: "turn", At: own.state.Assigned.At, Instructs: true}}
		},
		"the other is a departure": func(p *turnPair, own *flownOn) {
			own.m.levels = recordedLevels{p.id(0): {FlightID: p.id(0), AltitudeFt: 4000, Role: contract.RoleDeparture}}
		},
		"the other has no flight ID": func(_ *turnPair, own *flownOn) { own.input.World.Tracks[0].FlightID = "" },
		"no heading is clear of everybody": func(_ *turnPair, own *flownOn) {
			around := own.input.World.Ownship.Position()
			for bearing := 0.0; bearing < 360; bearing += 45 {
				at := around.Destination(bearing, 5)
				own.input.World.Tracks = append(own.input.World.Tracks, contract.Track{ID: "ring", LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
					AltitudeFtMSL: 4000, GroundTrackDeg: bearing, GroundspeedKts: 100, Class: contract.TrackParticipant, Motion: contract.MotionMoving})
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := convergingPair()
			change(p, p.flown[1])
			assert.Empty(t, p.turned(t))
			if name == "no heading is clear of everybody" {
				said, _ := p.observed(t, 1)
				require.NotNil(t, said)
				assert.Equal(t, "N102, traffic, eleven o'clock, six miles, four thousand, E75L.", said.Text)
			}
		})
	}
}

// Wherever the two are, whatever each flies, and though each sees the other where it was
// a while ago, two positions never turn both. The one turned is not on a final, and is
// not taken to one or across one.
func TestTwoPositionsNeverTurnBothAndNeverAcrossAFinal(t *testing.T) {
	finals := []final{ohareFinal("27R"), ohareFinal("27C"), ohareFinal("28C")}
	turns := map[string]int{}
	for _, north := range []float64{-6, -3, -1, 0, 1, 2, 4, 7} {
		for _, apart := range [][2]float64{{4, 0}, {6, 0}, {4, 3}, {3, 5}, {5, -4}} {
			for own := 0.0; own < 360; own += 30 {
				for other := 0.0; other < 360; other += 30 {
					for _, late := range []time.Duration{0, 10 * time.Second} {
						p := newTurnPair([3]float64{13, north, own}, [3]float64{13 + apart[0], north + apart[1], other})
						for i, a := range p.flown {
							seen := &a.input.World.Tracks[0]
							was := p.flown[1-i].input.World.Ownship
							was.HeadingDeg = math.Mod(was.HeadingDeg+180, 360)
							was.GroundTrackDeg = was.HeadingDeg
							at := was.Ahead(late)
							seen.LatitudeDeg, seen.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
						}
						turned := p.turned(t)
						require.LessOrEqual(t, len(turned), 1, "%.0f north, %v apart, flying %.0f and %.0f, seen %s late", north, apart, own, other, late)
						for i, a := range p.flown {
							if len(turned) == 0 || turned[0] != p.id(i) {
								continue
							}
							turns[p.id(i)]++
							_, state := p.observed(t, i)
							path := a.input.World.Ownship.Vectored(state.Assigned.HeadingTrueDeg)
							for _, f := range finals {
								start := path(0)
								out, left := f.position(start.LatitudeDeg, start.LongitudeDeg)
								offCourse := math.Abs(angleBetween(a.input.World.Ownship.HeadingDeg, f.trueCourse))
								require.False(t, out > 0 && math.Abs(left) <= nearFinalNM && offCourse <= nearFinalDeg, "turned off the final")
								for after := time.Duration(0); after <= 2*time.Minute; after += 10 * time.Second {
									at := path(after)
									out, now := f.position(at.LatitudeDeg, at.LongitudeDeg)
									require.False(t, out > 0 && math.Signbit(now) != math.Signbit(left), "%.0f north, flying %.0f: turned to %.0f, across %s",
										north, a.input.World.Ownship.HeadingDeg, state.Assigned.HeadingTrueDeg, f.runway)
								}
							}
						}
					}
				}
			}
		}
	}
	assert.Greater(t, turns["ai:N102"], 50, "the higher flight ID is turned")
	assert.NotZero(t, turns["ai:N101"], "and the lower for one flying down a final")
}

// The arrival turned is kept from the traffic, given its way back within awayMost and a
// little, and cleared for its approach.
func TestAnArrivalTurnedForTrafficComesBack(t *testing.T) {
	const every = 4 * time.Second
	p := convergingPair()
	own := p.flown[1]
	start := own.input.OccurredAt
	heading := own.input.World.Ownship.HeadingDeg
	var turnedAt, back time.Duration
	nearest := math.Inf(1)
	for elapsed := time.Duration(0); own.state.Approach == nil; elapsed += every {
		require.Less(t, elapsed, 25*time.Minute, "never cleared for its approach")
		_, state := p.observed(t, 1)
		switch {
		case state.TurnsAway > own.state.TurnsAway:
			require.Zero(t, turnedAt, "turned for the same traffic twice")
			turnedAt = elapsed + every
		case turnedAt > 0 && back == 0 && state.Vectoring != nil && state.Vectoring.AwayAt.IsZero():
			back = elapsed + every
		}
		if state.Assigned != nil {
			state.Assigned.Heard, state.Assigned.ReadBack = true, true
			if state.Assigned.HeadingDeg != 0 {
				heading = state.Assigned.HeadingTrueDeg
			}
		}
		state.Unheard = nil
		own.state = state
		for i, a := range p.flown {
			ship := &a.input.World.Ownship
			at := ship.Ahead(every)
			if i == 1 {
				at = ship.Vectored(heading)(every)
				// Three degrees a second towards it.
				turn := angleBetween(heading, ship.HeadingDeg)
				ship.HeadingDeg = math.Mod(ship.HeadingDeg+math.Max(-12, math.Min(12, turn))+360, 360)
				ship.GroundTrackDeg = ship.HeadingDeg
			}
			ship.LatitudeDeg, ship.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
			a.input.OccurredAt = start.Add(elapsed + every)
			a.input.World.ObservedAt = a.input.OccurredAt
		}
		p.see()
		here := own.input.World.Ownship.Position()
		nearest = math.Min(nearest, here.DistanceNM(p.flown[0].input.World.Ownship.Position()))
	}
	assert.NotZero(t, turnedAt)
	assert.NotZero(t, back)
	assert.GreaterOrEqual(t, back-turnedAt, awayLeast)
	assert.LessOrEqual(t, back-turnedAt, awayMost+every)
	assert.GreaterOrEqual(t, nearest, 3.0)
}

// Traffic that stays between an arrival and its final does not keep it away for good.
func TestAnArrivalIsTurnedBackWhateverStaysInTheWay(t *testing.T) {
	kept := func(since time.Duration) bool {
		p := convergingPair()
		own := p.flown[1]
		f, _, drawn := own.m.vectoredApproach(t.Context(), own.input, *own.state.Vectoring)
		require.True(t, drawn)
		back, _ := f.wayBack(own.input.World.Ownship)
		own.input.World.Ownship.HeadingDeg, own.input.World.Ownship.GroundTrackDeg = back, back
		in := own.input.World.Ownship.Position()
		in = in.Destination(back, 4)
		traffic := &own.input.World.Tracks[0]
		traffic.LatitudeDeg, traffic.LongitudeDeg, traffic.GroundspeedKts = in.LatitudeDeg, in.LongitudeDeg, 60
		own.state.Vectoring.AwayAt, own.state.Vectoring.AwayFrom = own.input.OccurredAt.Add(-since), p.id(0)
		return own.m.keptAway(t.Context(), own.state, own.input)
	}
	assert.True(t, kept(awayLeast-time.Second))
	assert.True(t, kept(awayMost-time.Second), "the way back is into it")
	assert.False(t, kept(awayMost))
}

// A turn no pilot heard was not one, and may be given again.
func TestATurnForTrafficNeverHeardIsPutBack(t *testing.T) {
	p := convergingPair()
	_, state := p.observed(t, 1)
	require.EqualValues(t, 1, state.TurnsAway)
	require.Len(t, state.Unheard, 1)
	state.unsay(unsaid{ID: state.Unheard[0].ID})
	assert.Zero(t, state.TurnsAway)
	assert.True(t, state.TurnedAt.IsZero())
	assert.True(t, state.Vectoring.AwayAt.IsZero())
}
