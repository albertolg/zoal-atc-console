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

// authority is shared movement authority in memory, enforcing the contract's
// own compatibility rule rather than a second copy of it. The Redis store is
// tested against real Redis; what these scenarios need is a field on which some
// other aircraft has already been given a taxiway.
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

// give hands one piece of pavement to somebody who is not the aircraft under
// test, which is the situation every one of these scenarios is about.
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

// scenarioNow is the clock the scenario harness starts on. A track stamped from
// the wall clock would be in that clock's future, which Track.Age deliberately
// refuses to age at all: a return from later than now is not evidence.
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

// The whole point of shared authority: another console has already sent an
// aircraft the other way down the taxiway this route needs.
func TestGroundHoldsAnAircraftWhosePavementIsAlreadyGivenAway(t *testing.T) {
	zones := newAuthority()
	// Somebody else is taxiing inbound from A2 toward A1, against the route a
	// departure off Gate 12 needs.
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

// A line of aircraft going the same way down one taxiway is what a queue is.
// Refusing it would stop a busy field working.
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

// An aircraft ahead on the same taxiway that turns off it is a queue until it
// does. Into Atlanta on 4 December DAL1237, taxiing in to F9, was held with
// "hold position, traffic" twice, because the AI arrival ahead of it would turn
// off into T1 a mile on, and the only aircraft in its way was in front of it
// going the same way.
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

// A target this console cannot name might be a vehicle, might be stopped, might
// be anything. Taxiing an aircraft into it and finding out is not an option.
func TestGroundHoldsForAnUnidentifiedTargetOnTheRoute(t *testing.T) {
	_, zones := heldForAnUnknown(t)
	assert.Empty(t, zones.places("flight-1"))
}

// A position old enough that the aircraft could have taxied most of a segment
// is not evidence of a blocked taxiway or of a clear one.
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

// An identified aircraft seen a moment ago is one a controller can reason
// about, and FAA 3-7-1's answer to it is a follow instruction. The aircraft is
// taxied behind it rather than stopped, and told what to look for.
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

// The callsign when there is no type. It is worse — a pilot cannot read it off
// the aircraft in front — but it is something to look for, where nothing is not.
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

// An aircraft this console can name neither way is not a follow: the pilot
// would have nothing to look for. It holds, which is where an unnameable
// target belongs anyway.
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

// Two aeroplanes nose to nose on one taxiway, which is the first thing in G2's
// list and produced nothing at all until now. It is not a queue and there is
// nobody to follow: the aircraft stops.
func TestGroundHoldsForAnAircraftComingTheOtherWay(t *testing.T) {
	zones := newAuthority()
	// The route runs gate12 -> a1 -> a2 on a bearing of about 059. This one is
	// coming back down it.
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

// A target creeping at a knot reports a direction that is mostly its position
// wandering. At Hanoi KJ512 was on V at 1.2 knots "tracking" 108, against the
// way the route ran, and AC21 was held at its stand 360 metres away (G66). It is
// traffic ahead, and the taxi goes out behind it.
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

// The same aircraft going the same way is a leader. Direction is the whole
// difference between the two, and it is only asked of a target that is moving.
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

// A follow confers no runway authority. FAA 3-7-2 wants the hold short said
// anyway, and this is the instruction where both appear at once.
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

// Something on the pavement that is not an aeroplane cannot be followed: a
// pilot told to follow it has nothing to look for that this console can name.
func TestAVehicleOnTheRouteHoldsRatherThanLeads(t *testing.T) {
	vehicle := target("vehicle-1", "a2", scenarioNow)
	vehicle.Identification = contract.IdentificationCorrelated
	vehicle.Actor = contract.ActorVehicle
	vehicle.Callsign = "OPS12"

	heldNotFollowing(t, vehicle)
}

// Traffic somewhere else on the field is not traffic on this route.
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

// An instruction the aircraft never heard was never issued, and the pavement it
// reserved belongs to nobody.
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

// Release follows the aircraft rather than the clock: what it is past goes
// back, and the concrete it is on does not.
func TestPavementGoesBackAsTheAircraftIsSeenPastIt(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))

	_, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	issued := zones.places("flight-1")
	require.NotEmpty(t, issued)

	// The aircraft is now at A3, most of the way down its route.
	h.World(seeing("a3"))
	_, err = h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	remaining := zones.places("flight-1")
	assert.Less(t, len(remaining), len(issued), "what it is past is somebody else's again")
	assert.NotEmpty(t, remaining, "and the pavement ahead of it is not")

	// The taxiway behind it genuinely is free for an aircraft coming the other
	// way now.
	behind := contract.Segment("FAA-COMPLEX", "flight-1", "FAA_COMPLEX_GATE12", "FAA_COMPLEX_A1")
	assert.NotContains(t, remaining, behind.Place)
}

// A flight session that ended is a different journey. Whatever pavement the old
// one was holding is nobody's.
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

// As activation delivers it: no facility and no frequency. The airport is the
// one Ground's record is about (#1079).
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

// Shared authority this console cannot reach is not permission to issue
// movement authority anyway: the reason it exists is that another console may
// have given this pavement away already.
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

// A console assembled without shared authority is one console, and one
// console's Ground already sees every route it issued. Refusing to move anybody
// would make the port mandatory by stealth.
func TestGroundWithNoSharedAuthorityStillTaxisAircraft(t *testing.T) {
	h := complexGround(t, taxiRequest())
	h.World(seeing("gate12"))

	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, " via ")
}

// joining is another aircraft that has already been given the route onto Alfa
// at A3 from a taxiway of its own, and is going the same way from there (#1081).
func joining(zones *authority) {
	zones.give(contract.Segment("FAA-COMPLEX", "joiner", "FAA_COMPLEX_NRAMP", "FAA_COMPLEX_A3"))
	zones.give(contract.Intersection("FAA-COMPLEX", "joiner", "FAA_COMPLEX_NRAMP", "FAA_COMPLEX_A3", "FAA_COMPLEX_A4"))
	zones.give(contract.Segment("FAA-COMPLEX", "joiner", "FAA_COMPLEX_A3", "FAA_COMPLEX_A4"))
}

// Two aircraft joining one taxiway from different ones are a queue with an
// order, not a conflict. At Toronto on 26 November three feeders onto the line
// for 06L were held "hold position, traffic" for minutes at a time, each until
// the one ahead had been seen past the join.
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

	// And the aircraft is told where, as well as the pilot: an AI aircraft
	// flies the element, not the words (UAL682 at San Diego, 1 December).
	require.Len(t, result.Transmission.Elements, 1)
	at := result.Transmission.Elements[0].GiveWayAt
	require.NotNil(t, at, "the join to give way at")
	assert.Contains(t, result.Transmission.Elements[0].Route, *at, "a point on the route")
}

// An aircraft that took the join first is not described if the picture does
// not have it, and the taxi goes out plainly: Ground's spacing watch is what
// stops an aircraft that closes on somebody, not a hold at the gate.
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

// A join is a merge only onto the same exit. Leaving the intersection the way
// somebody else is coming into it is still a hold.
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
