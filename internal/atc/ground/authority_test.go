package ground_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// authority is an in-memory contract.SurfaceZones that applies the contract's
// own compatibility rule. The Redis store has its own tests against real Redis.
type authority struct {
	held map[string][]contract.SurfaceZone
	fail bool
}

func newAuthority() *authority {
	return &authority{held: map[string][]contract.SurfaceZone{}}
}

func (a *authority) Reserve(_ context.Context, zones []contract.SurfaceZone) (contract.SurfaceReservation, error) {
	if a.fail {
		return contract.SurfaceReservation{}, assertError("shared authority is unreachable")
	}
	var conflicts []contract.SurfaceZone
	for _, wanted := range zones {
		// As the real one does: a zone it would not store is not granted here either.
		if err := wanted.Validate(); err != nil {
			return contract.SurfaceReservation{}, err
		}
		for _, standing := range a.held[wanted.Key()] {
			if standing.FlightID != wanted.FlightID && !standing.Compatible(wanted) {
				conflicts = append(conflicts, standing)
			}
		}
	}
	if len(conflicts) > 0 {
		return contract.SurfaceReservation{Conflicts: conflicts}, nil
	}
	var merging []contract.SurfaceZone
	for _, wanted := range zones {
		if len(a.without(wanted.Key(), wanted.FlightID)) < len(a.held[wanted.Key()]) {
			continue // a join already held was given its order when taken
		}
		for _, standing := range a.held[wanted.Key()] {
			if wanted.Merges(standing) {
				merging = append(merging, standing)
			}
		}
	}
	for _, wanted := range zones {
		a.held[wanted.Key()] = append(a.without(wanted.Key(), wanted.FlightID), wanted)
	}
	return contract.SurfaceReservation{Granted: true, Merging: merging}, nil
}

func (a *authority) Release(_ context.Context, facility, flightID string, places ...string) error {
	if len(places) == 0 {
		for key := range a.held {
			if strings.HasPrefix(key, strings.ToUpper(facility)+":") {
				a.held[key] = a.without(key, flightID)
			}
		}
		return nil
	}
	for _, place := range places {
		key := strings.ToUpper(facility) + ":" + place
		a.held[key] = a.without(key, flightID)
	}
	return nil
}

func (a *authority) Held(_ context.Context, facility, flightID string) ([]contract.SurfaceZone, error) {
	var held []contract.SurfaceZone
	for key, zones := range a.held {
		if !strings.HasPrefix(key, strings.ToUpper(facility)+":") {
			continue
		}
		for _, zone := range zones {
			if zone.FlightID == flightID {
				held = append(held, zone)
			}
		}
	}
	return held, nil
}

func (a *authority) without(key, flightID string) []contract.SurfaceZone {
	kept := make([]contract.SurfaceZone, 0, len(a.held[key]))
	for _, zone := range a.held[key] {
		if zone.FlightID != flightID {
			kept = append(kept, zone)
		}
	}
	return kept
}

// give reserves a piece of pavement for the flight named in the zone, normally
// an aircraft other than the one under test.
func (a *authority) give(zone contract.SurfaceZone) {
	zone.Until = time.Now().Add(10 * time.Minute)
	a.held[zone.Key()] = append(a.held[zone.Key()], zone)
}

func (a *authority) places(flightID string) []string {
	return a.placesAt("FAA-COMPLEX", flightID)
}

// placesAt is what a flight holds at a field.
func (a *authority) placesAt(facility, flightID string) []string {
	held, _ := a.Held(context.Background(), facility, flightID)
	places := make([]string, 0, len(held))
	for _, zone := range held {
		places = append(places, zone.Place)
	}
	return places
}

type assertError string

func (e assertError) Error() string { return string(e) }

// complexGroundHolding is the fictional field with shared movement authority
// attached.
func complexGroundHolding(t *testing.T, model contract.LanguageModel, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	return groundGiven(t, ground.Dependencies{
		Model: model, Surfaces: surfaces(), Stations: stations(), Zones: zones,
	})
}

// seeing puts the aircraft on the field with traffic around it.
func seeing(where string, tracks ...contract.Track) contract.WorldView {
	view := at(where)
	view.Tracks = tracks
	return view
}

// scenarioNow is the clock the scenario harness starts on. Tracks must be
// stamped from it: a wall-clock time would be in its future, and Track.Age
// refuses to age a return from later than now.
var scenarioNow = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// target is one aircraft standing somewhere on the field.
func target(id, where string, seen time.Time) contract.Track {
	return contract.Track{
		ID: id, Class: contract.TrackParticipant, OnGround: true,
		LatitudeDeg: places[where][0], LongitudeDeg: places[where][1],
		ObservedAt: seen, Source: contract.SourceObserved,
		Accuracy: contract.AccuracyCoarse, Actor: contract.ActorAircraft,
		Motion: contract.MotionStopped,
	}
}

func taxiRequest() contract.LanguageModel {
	return judging("taxi_request", 0.95, map[string]string{"destination": "runway 25"})
}

// Another aircraft already holds, in the opposite direction, a taxiway this
// route needs.
func TestGroundHoldsAnAircraftWhosePavementIsAlreadyGivenAway(t *testing.T) {
	zones := newAuthority()
	// Another aircraft is taxiing from A2 toward A1, against the route a
	// departure from Gate 12 needs.
	zones.give(contract.Segment("FAA-COMPLEX", "other", "FAA_COMPLEX_A2", "FAA_COMPLEX_A1"))

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	said := result.Transmission.Text
	assert.Contains(t, said, "hold position")
	assert.Contains(t, said, "traffic on A", "and it says what the taxiway is busy with")
	assert.NotContains(t, said, " via ", "an aircraft held for traffic is not also cleared to move")

	// None of the route was taken on behalf of an instruction nobody spoke.
	assert.Empty(t, zones.places("flight-1"))

	// The request is still open, so the pilot does not have to ask again.
	state := groundState(t, h)
	require.NotNil(t, state.TaxiConversation)
	assert.Equal(t, "25", state.TaxiConversation.Destination)
	assert.Nil(t, state.Taxi, "and no instruction is in force")
}

// Aircraft going the same way down one taxiway are a queue, not a conflict.
func TestGroundStillTaxisBehindAnAircraftGoingTheSameWay(t *testing.T) {
	zones := newAuthority()
	zones.give(contract.Segment("FAA-COMPLEX", "ahead", "FAA_COMPLEX_A1", "FAA_COMPLEX_A2"))

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, " via ")
	assert.NotEmpty(t, zones.places("flight-1"), "and it holds the pavement it was given")
}

// An aircraft ahead going the same way is a queue even when it will turn off
// the shared taxiway before this one does.
func TestGroundTaxisBehindAnAircraftThatTurnsOffAhead(t *testing.T) {
	zones := newAuthority()
	zones.give(contract.Segment("FAA-COMPLEX", "ahead", "FAA_COMPLEX_A1", "FAA_COMPLEX_A2"))
	zones.give(contract.Intersection("FAA-COMPLEX", "ahead", "FAA_COMPLEX_A1", "FAA_COMPLEX_A2", "FAA_COMPLEX_NRAMP"))

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, " via ")
	assert.NotContains(t, result.Transmission.Text, "hold position")
	assert.Contains(t, zones.places("flight-1"), "intersection:FAA_COMPLEX_A2",
		"and it holds the point the other turns off at")
}

// An unidentified target may be a vehicle or may be stopped, so Ground does not
// taxi an aircraft into it.
func TestGroundHoldsForAnUnidentifiedTargetOnTheRoute(t *testing.T) {
	_, zones := heldForAnUnknown(t)
	assert.Empty(t, zones.places("flight-1"))
}

// A position old enough that the aircraft could have taxied most of a segment
// is evidence of neither a blocked taxiway nor a clear one.
func TestGroundHoldsForATargetTooOldToBelieve(t *testing.T) {
	zones := newAuthority()
	stale := target("known-1", "a2", scenarioNow.Add(-2*time.Minute))
	stale.Identification = contract.IdentificationCorrelated

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", stale))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold position")
}

// FAA 7110.65 3-7-1 answers an identified, recently seen aircraft ahead with a
// follow instruction. The aircraft is taxied behind it and told what to look
// for.
func TestGroundTaxisBehindAnIdentifiedAircraftItCanSee(t *testing.T) {
	zones := newAuthority()
	known := target("known-2", "a2", scenarioNow)
	known.Identification = contract.IdentificationCorrelated
	known.AircraftType = "A320"
	known.Callsign = "N123AB"

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", known))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, " via ")
	assert.Contains(t, result.Transmission.Text, "follow the A320",
		"the type, because that is what a pilot can see out of the window")
	assert.NotContains(t, result.Transmission.Text, "hold position")
	assert.NotEmpty(t, zones.places("flight-1"), "and it still takes its pavement")
}

// Without a type, the follow names the callsign. A pilot can rarely read it off
// the aircraft ahead, but it is better than nothing to look for.
func TestAFollowFallsBackToTheCallsign(t *testing.T) {
	zones := newAuthority()
	known := target("known-3", "a2", scenarioNow)
	known.Identification = contract.IdentificationCorrelated
	known.Callsign = "N123AB"

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", known))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "follow N123AB")
}

// An aircraft with neither type nor callsign gives the pilot nothing to look
// for, so Ground holds instead of issuing a follow.
func TestAnAircraftWithNothingToDescribeItHoldsRatherThanLeads(t *testing.T) {
	zones := newAuthority()
	anonymous := target("known-4", "a2", scenarioNow)
	anonymous.Identification = contract.IdentificationCorrelated

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", anonymous))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold position")
	assert.NotContains(t, result.Transmission.Text, "follow")
	assert.Empty(t, zones.places("flight-1"))
}

// Opposite-direction traffic on the same taxiway is neither a queue nor
// something to follow, so the aircraft holds.
func TestGroundHoldsForAnAircraftComingTheOtherWay(t *testing.T) {
	zones := newAuthority()
	// The route gate12 -> a1 -> a2 bears about 059; this one is coming back
	// down it.
	opposing := target("known-5", "a2", scenarioNow)
	opposing.Identification = contract.IdentificationCorrelated
	opposing.AircraftType = "B738"
	opposing.Motion = contract.MotionMoving
	opposing.GroundTrackDeg = 239
	opposing.GroundspeedKts = 12

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", opposing))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold position")
	assert.NotContains(t, result.Transmission.Text, "follow",
		"nobody follows an aircraft coming at them")
	assert.Empty(t, zones.places("flight-1"))
}

// At about a knot, a target's reported track is mostly position noise, so it
// does not count as opposing traffic. The aircraft is taxied out behind it.
func TestATargetCreepingAgainstTheRouteIsNotComingAtAnybody(t *testing.T) {
	zones := newAuthority()
	creeping := target("known-7", "a2", scenarioNow)
	creeping.Identification = contract.IdentificationCorrelated
	creeping.AircraftType = "B733"
	creeping.Motion = contract.MotionMoving
	creeping.GroundTrackDeg = 239
	creeping.GroundspeedKts = 1.2

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", creeping))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "hold position")
	assert.Contains(t, result.Transmission.Text, "follow the B733")
}

// The same aircraft going the same way is followed. Direction decides between
// the two, and only for a target that is moving.
func TestTheSameAircraftGoingTheSameWayIsFollowed(t *testing.T) {
	zones := newAuthority()
	leading := target("known-6", "a2", scenarioNow)
	leading.Identification = contract.IdentificationCorrelated
	leading.AircraftType = "B738"
	leading.Motion = contract.MotionMoving
	leading.GroundTrackDeg = 59

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", leading))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "follow the B738")
	assert.NotContains(t, result.Transmission.Text, "hold position")
}

// A follow confers no runway authority, and FAA 7110.65 3-7-2 still requires
// the hold short, so the instruction carries both.
func TestAFollowDoesNotReplaceTheHoldShort(t *testing.T) {
	zones := newAuthority()
	leading := target("known-7", "a2", scenarioNow)
	leading.Identification = contract.IdentificationCorrelated
	leading.AircraftType = "A320"

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", leading))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "follow the A320")
	assert.Contains(t, result.Transmission.Text, "hold short of runway one four")
	assert.Equal(t, "14", groundState(t, h).Taxi.HoldShort)
}

// A follow must name an aircraft, so a vehicle on the route is a hold.
func TestAVehicleOnTheRouteHoldsRatherThanLeads(t *testing.T) {
	vehicle := target("vehicle-1", "a2", scenarioNow)
	vehicle.Identification = contract.IdentificationCorrelated
	vehicle.Actor = contract.ActorVehicle
	vehicle.Callsign = "OPS12"

	heldNotFollowing(t, vehicle)
}

func TestTrafficOffTheRouteDoesNotHoldAnybody(t *testing.T) {
	zones := newAuthority()
	elsewhere := target("unknown-2", "offfield", scenarioNow)

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", elsewhere))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, " via ")
}

// An instruction the aircraft never heard was never issued, so the pavement
// reserved for it is released.
func TestPavementIsGivenBackWhenTheInstructionIsNotDelivered(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.NotEmpty(t, zones.places("flight-1"))

	_, err = h.Delivery(t.Context(), contract.DeliveryResult{
		TransmissionID: result.Transmission.ID,
		Delivered:      false, Reason: "aircraft_not_on_frequency",
	})
	require.NoError(t, err)

	assert.Empty(t, zones.places("flight-1"),
		"holding it would block others on behalf of an instruction that does not exist")
}

// Release follows the aircraft's position rather than the clock: pavement
// behind it goes back, and the pavement it is on or has ahead does not.
func TestPavementGoesBackAsTheAircraftIsSeenPastIt(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	_, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	issued := zones.places("flight-1")
	require.NotEmpty(t, issued)

	// The aircraft is now at A2, short of the runway it holds short of.
	h.World(seeing("a2"))
	_, err = h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	remaining := zones.places("flight-1")
	assert.Less(t, len(remaining), len(issued), "what it is past is somebody else's again")
	assert.NotEmpty(t, remaining, "and the pavement ahead of it is not")

	// The taxiway behind it is free for an aircraft coming the other way.
	behind := contract.Segment("FAA-COMPLEX", "flight-1", "FAA_COMPLEX_GATE12", "FAA_COMPLEX_A1")
	assert.NotContains(t, remaining, behind.Place)
}

// Pavement held for a flight session is released when that session ends.
func TestAnEndedFlightSessionGivesItsPavementBack(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	_, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotEmpty(t, zones.places("flight-1"))

	_, err = h.WorldChanged(t.Context(), contract.WorldSessionEnded, "")
	require.NoError(t, err)
	assert.Empty(t, zones.places("flight-1"))
}

// Activation delivers a session end with no facility and no frequency, so the
// airport comes from Ground's own record.
func TestAnEndedSessionWithNoStationGivesItsPavementBack(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	_, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotEmpty(t, zones.places("flight-1"))

	result, err := h.SessionEnded(t.Context(), "ai_console_stopping")
	require.NoError(t, err)
	assert.Equal(t, "ground_flight_session_ended", result.Outcome.NoActionReason)
	assert.Empty(t, zones.places("flight-1"))
}

// If shared authority cannot be reached, another console may already have given
// this pavement away, so the aircraft holds.
func TestAnUnreachableAuthorityHoldsTheAircraftRatherThanGuessing(t *testing.T) {
	zones := newAuthority()
	zones.fail = true

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err, "a broken port is not a failed turn: the pilot still gets an answer")

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold position")
}

// Shared authority is optional: without it, Ground still taxis aircraft.
func TestGroundWithNoSharedAuthorityStillTaxisAircraft(t *testing.T) {
	h := complexGround(t, taxiRequest())
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, " via ")
}

// joining gives another aircraft the route onto Alfa at A3 from its own
// taxiway, going the same way as the route under test from there.
func joining(zones *authority) {
	zones.give(contract.Segment("FAA-COMPLEX", "joiner", "FAA_COMPLEX_NRAMP", "FAA_COMPLEX_A3"))
	zones.give(contract.Intersection("FAA-COMPLEX", "joiner", "FAA_COMPLEX_NRAMP", "FAA_COMPLEX_A3", "FAA_COMPLEX_A4"))
	zones.give(contract.Segment("FAA-COMPLEX", "joiner", "FAA_COMPLEX_A3", "FAA_COMPLEX_A4"))
}

// Two aircraft joining one taxiway from different ones are a queue with an
// order. The second is taxied and told to give way, not held until the first
// has passed the join.
func TestAnAircraftJoiningBehindAnotherGivesWayRatherThanHolds(t *testing.T) {
	zones := newAuthority()
	joining(zones)
	joiner := target("joiner-track", "nramp", scenarioNow)
	joiner.FlightID = "joiner"
	joiner.Identification = contract.IdentificationCorrelated
	joiner.AircraftType = "DH8D"
	joiner.Callsign = "JZA838"

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", joiner))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	said := result.Transmission.Text
	assert.Contains(t, said, " via ")
	assert.Contains(t, said, "give way to the DH8D", "it took the join first, so it goes first")
	assert.NotContains(t, said, "hold position")
	assert.NotEmpty(t, zones.places("flight-1"))
	var kinds []string
	for _, event := range result.Events {
		kinds = append(kinds, event.Kind)
	}
	assert.Contains(t, kinds, "ground.taxi_gives_way")

	// The element carries the give-way point as well as the words, because an
	// AI aircraft acts on the element.
	require.Len(t, result.Transmission.Elements, 1)
	at := result.Transmission.Elements[0].GiveWayAt
	require.NotNil(t, at, "the join to give way at")
	assert.Contains(t, result.Transmission.Elements[0].Route, *at, "a point on the route")
}

// When the aircraft that holds the join is not in the picture there is nobody
// to describe, so the taxi goes out plainly. Ground's spacing watch stops an
// aircraft that closes on another.
func TestAJoinWithNobodyInThePictureTaxisPlainly(t *testing.T) {
	zones := newAuthority()
	joining(zones)

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, " via ")
	assert.NotContains(t, result.Transmission.Text, "give way")
	assert.NotContains(t, result.Transmission.Text, "hold position")
}

// A join is a merge only onto the same exit. Leaving an intersection the way
// somebody else is entering it is still a hold.
func TestAJoinOntoTrafficComingTheOtherWayStillHolds(t *testing.T) {
	zones := newAuthority()
	zones.give(contract.Intersection("FAA-COMPLEX", "other", "FAA_COMPLEX_A4", "FAA_COMPLEX_A3", "FAA_COMPLEX_NRAMP"))

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold position")
}

// givenToTower is an aircraft taxiing to runway 25 that Tower has taken at this
// hold line, and that has gone to Tower's channel.
func givenToTower(t *testing.T, zones contract.SurfaceZones, where, runway string) *scenario.Harness {
	t.Helper()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))
	_, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NoError(t, h.Played(t.Context()))
	h.World(seeing(where))
	_, err = h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, err = h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", runway))
	require.NoError(t, err)
	require.NoError(t, h.Played(t.Context()))
	h.Tune(118_800_000)
	return h
}

// Crossing a runway on Tower's channel, an aircraft is still taxiing its route,
// and the pavement behind it goes back as it is seen past it.
func TestPavementGoesBackWhileTowerCrossesTheAircraft(t *testing.T) {
	zones := newAuthority()
	h := givenToTower(t, zones, "hold14", "14")
	require.Equal(t, "14", groundState(t, h).AwayAtTower)
	before := zones.places("flight-1")

	h.World(seeing("a3"))
	_, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	after := zones.places("flight-1")
	assert.Less(t, len(after), len(before))
	assert.NotEmpty(t, after, "what is ahead of it is still its own")
	assert.NotNil(t, groundState(t, h).Taxi)
}

// Once a departure is in the air none of its route is its own. Kept until it
// lapsed, it held another aircraft's pushback for nine minutes.
func TestADepartureInTheAirHoldsNoPavement(t *testing.T) {
	zones := newAuthority()
	h := givenToTower(t, zones, "hold25", "25")
	require.True(t, groundState(t, h).HandedToTower)
	require.NotEmpty(t, zones.places("flight-1"))

	flying := seeing("hold25")
	flying.Ownship.OnGround = false
	h.World(flying)
	_, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, zones.places("flight-1"))
	assert.Nil(t, groundState(t, h).Taxi, "and it is given back once")
}
