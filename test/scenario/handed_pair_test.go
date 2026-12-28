package scenario_test

import (
	"context"
	"maps"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// sharedLevels is the level record every position reads and writes.
type sharedLevels map[string]contract.LevelAssignment

func (l sharedLevels) Assign(_ context.Context, a contract.LevelAssignment) error {
	if standing, found := l[a.FlightID]; !found || !standing.At.After(a.At) {
		l[a.FlightID] = a
	}
	return nil
}

func (l sharedLevels) Assigned(_ context.Context, id string) (contract.LevelAssignment, bool, error) {
	a, found := l[id]
	return a, found, nil
}

// underTheCentre is a terminal area to 12,500 feet with a centre over it.
var underTheCentre = contract.AirspaceFunc(func(_ context.Context, _, _, altitudeFt float64) (contract.StationView, bool, error) {
	if altitudeFt <= 12500 {
		return contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", Name: "OTTAWA DEPARTURE",
			Role: contract.RoleDeparture, FrequencyHz: departureChannel}, true, nil
	}
	return contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
})

// allTheCentres is the sky as the centre works it once it has the aircraft.
var allTheCentres = contract.AirspaceFunc(func(ctx context.Context, latitude, longitude, _ float64) (contract.StationView, bool, error) {
	return underTheCentre(ctx, latitude, longitude, 13000)
})

// pairWorked is two departures of one position, both given twelve thousand. The
// first is handed to the centre, and then they converge.
type pairWorked struct {
	levels       sharedLevels
	first, other *scenario.Harness
	centre       *scenario.Harness
	firstID      string
	otherID      string
	handed       contract.CoordinationEffect
}

func departing(t *testing.T, levels sharedLevels, id string) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(departure.New(departure.Dependencies{
		Model: &sequence{turns: []judgement{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
			{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "36000"}},
		}},
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW", Name: "Ottawa", LatitudeDeg: 45.3225, LongitudeDeg: -75.6692,
				ElevationFt: 374, TransitionAltitudeFt: 18000, MagneticVariationDeg: -13.5, MagneticVariationKnown: true}, true, nil
		}),
		Airspace: underTheCentre, Levels: levels,
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: id, Callsign: "TEST123"})
	h.Station(contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", Name: "OTTAWA DEPARTURE", FrequencyHz: departureChannel})
	h.Tune(departureChannel).World(contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 45.36, LongitudeDeg: -75.62, AltitudeFtMSL: 2500, HeadingDeg: 45, GroundspeedKts: 210}})
	for _, said := range []string{"departure, two thousand", "request flight level three six zero"} {
		_, err = h.Pilot(context.Background(), said)
		require.NoError(t, err)
	}
	require.Equal(t, 12000, levels[id].AltitudeFt)
	return h
}

func handedPair(t *testing.T, firstID, otherID string) *pairWorked {
	t.Helper()
	p := &pairWorked{levels: sharedLevels{}, firstID: firstID, otherID: otherID}
	p.first, p.other = departing(t, p.levels, firstID), departing(t, p.levels, otherID)
	own, _ := converging()
	contact, err := p.first.World(contract.WorldView{Ownship: own}).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, contact.Transmission)
	require.Contains(t, contact.Transmission.Text, "contact Montreal")
	p.handed = effect(t, contact.Coordination, "departure.handoff")
	return p
}

// converging is the two of them, a minute and more from losing separation.
func converging() (first, other contract.AircraftState) { return meetingIn(110 * time.Second) }

// meetingIn is the two of them, this long from the same place.
func meetingIn(until time.Duration) (first, other contract.AircraftState) {
	first = contract.AircraftState{LatitudeDeg: 45.5, LongitudeDeg: -75.4, AltitudeFtMSL: 11500, HeadingDeg: 45, GroundspeedKts: 210}
	other = first
	other.AltitudeFtMSL = 10500
	meet := first.Ahead(until)
	other.HeadingDeg = 315
	metres := 210 * until.Hours() * 1852
	other.LatitudeDeg = meet.LatitudeDeg + metres*math.Cos(135*math.Pi/180)/111320
	other.LongitudeDeg = meet.LongitudeDeg + metres*math.Sin(135*math.Pi/180)/(111320*math.Cos(meet.LatitudeDeg*math.Pi/180))
	return first, other
}

func seenAs(id string, a contract.AircraftState) contract.Track {
	return contract.Track{ID: "participant:" + id, FlightID: id, Class: contract.TrackParticipant, AircraftType: "A320",
		LatitudeDeg: a.LatitudeDeg, LongitudeDeg: a.LongitudeDeg, AltitudeFtMSL: a.AltitudeFtMSL,
		GroundTrackDeg: a.HeadingDeg, GroundspeedKts: a.GroundspeedKts, Motion: contract.MotionMoving}
}

// moved is the heading or level a position gives its own aircraft of the two on
// the next report, or nil.
func moved(t *testing.T, h *scenario.Harness, own contract.AircraftState, track contract.Track) *contract.Element {
	t.Helper()
	result, err := h.World(contract.WorldView{Ownship: own, Tracks: []contract.Track{track}}).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission == nil {
		return nil
	}
	for _, element := range result.Transmission.Elements {
		if element.Heading != nil || element.Altitude != nil {
			return &element
		}
	}
	return nil
}

// checkIn is the first aircraft calling the centre, which gives it no level.
func (p *pairWorked) checkIn(t *testing.T) {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    &sequence{turns: []judgement{{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "12000"}}}},
		Airspace: allTheCentres, Levels: p.levels,
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: p.firstID, Callsign: "TEST123"})
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	own, _ := converging()
	h.Tune(centreChannel).World(contract.WorldView{Ownship: own})
	_, err = h.Coordination(context.Background(), contract.CoordinationEvent{Kind: p.handed.Kind, From: p.handed.From,
		To: p.handed.To, FromStation: "CYOW_DEP", Payload: p.handed.Payload})
	require.NoError(t, err)
	heard, err := h.Pilot(context.Background(), "montreal center, one one thousand five hundred climbing one two thousand")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	require.Contains(t, heard.Transmission.Text, "radar contact")
	p.centre = h
	p.first.Tune(centreChannel)
}

// Of two aircraft one position works, the flight ID says which is moved. Each
// test runs both ways round.
var eitherWay = [][2]string{{"a", "b"}, {"b", "a"}}

// Until the centre has the aircraft handed on, one of the two is moved and it is
// the one Departure still has.
func TestOneOfAPairIsMovedWhileOneIsBetweenControllers(t *testing.T) {
	for _, ids := range eitherWay {
		t.Run(ids[0]+" handed on", func(t *testing.T) {
			p := handedPair(t, ids[0], ids[1])
			first, other := converging()
			assert.Nil(t, moved(t, p.first, first, seenAs(p.otherID, other)), "it is not Departure's any more")
			assert.NotNil(t, moved(t, p.other, other, seenAs(p.firstID, first)), "nobody moved either of the two")
		})
	}
}

// Once the centre has it and has moved it, Departure finds the two clear and
// leaves the other alone.
func TestDepartureLeavesAPairTheCentreHasWorked(t *testing.T) {
	for _, ids := range eitherWay {
		t.Run(ids[0]+" handed on", func(t *testing.T) {
			p := handedPair(t, ids[0], ids[1])
			p.checkIn(t)
			first, other := converging()
			level := moved(t, p.centre, first, seenAs(p.otherID, other))
			require.NotNil(t, level)
			require.NotNil(t, level.Altitude)
			assert.Nil(t, moved(t, p.other, other, seenAs(p.firstID, first)), "both were moved")
		})
	}
}

// With less than a minute left neither waits for the other, and both may move. Where
// Departure moves its own first, the centre may move the other as well: it
// keeps five miles and Departure's turn gives three. The two together still keep
// them apart.
func TestBothControllersMovingAPairKeepItApart(t *testing.T) {
	for _, ids := range eitherWay {
		t.Run(ids[0]+" handed on", func(t *testing.T) {
			p := handedPair(t, ids[0], ids[1])
			p.checkIn(t)
			first, other := meetingIn(90 * time.Second)
			turn := moved(t, p.other, other, seenAs(p.firstID, first))
			require.NotNil(t, turn)
			require.NotNil(t, turn.Heading)
			other.HeadingDeg = math.Mod(float64(*turn.Heading)-13.5+360, 360)

			moved(t, p.centre, first, seenAs(p.otherID, other))
			terminal := contract.Separation{LateralNM: 3}
			_, lost := terminal.LossWith(first, float64(p.levels[p.firstID].AltitudeFt),
				seenAs(p.otherID, other), float64(p.levels[p.otherID].AltitudeFt), 5*time.Minute)
			assert.False(t, lost, "the two moves undo each other")
		})
	}
}

// Both decide on the same report. One of the two is moved, whichever was handed on, and
// it is the same one whoever is asked first.
func TestTwoControllersDecidingAtOnceMoveOneOfAPair(t *testing.T) {
	for _, ids := range eitherWay {
		t.Run(ids[0]+" handed on", func(t *testing.T) {
			p := handedPair(t, ids[0], ids[1])
			p.checkIn(t)
			// Both positions see the loss, each with more than a minute to go.
			first, other := meetingIn(150 * time.Second)
			before := maps.Clone(p.levels)
			byCentre := moved(t, p.centre, first, seenAs(p.otherID, other))
			// Departure has not seen what the centre has just decided.
			clear(p.levels)
			maps.Copy(p.levels, before)
			byDeparture := moved(t, p.other, other, seenAs(p.firstID, first))
			assert.Equal(t, p.firstID < p.otherID, byCentre != nil)
			assert.Equal(t, p.otherID < p.firstID, byDeparture != nil)
		})
	}
}

// The one that is to move does not, whatever the reason. The other position does not
// wait for it for ever.
func TestTheOtherControllerMovesItsOwnWhereNothingComesOfWaiting(t *testing.T) {
	for _, ids := range eitherWay {
		t.Run(ids[0]+" handed on", func(t *testing.T) {
			p := handedPair(t, ids[0], ids[1])
			p.checkIn(t)
			waits, own, to, theirs := p.centre, 0, p.otherID, 1
			if p.firstID < p.otherID {
				waits, own, to, theirs = p.other, 1, p.firstID, 0
			}
			at := func(until time.Duration) *contract.Element {
				first, other := meetingIn(until)
				pair := []contract.AircraftState{first, other}
				return moved(t, waits, pair[own], seenAs(to, pair[theirs]))
			}
			assert.Nil(t, at(150*time.Second))
			assert.NotNil(t, at(90*time.Second), "nobody moved either of the two")
		})
	}
}
