package scenario_test

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The clearance travels, and the two packages never hear of each other.
//
// Delivery decided everything about a departure and kept it. Departure
// identified aircraft by geometry alone and began from whatever altitude the
// pilot reported. The strip is the fact between them: Delivery writes it,
// Departure reads it, and neither imports the other or knows it exists.

// publicBoard is the shared record with the store's own fence.
type publicBoard struct {
	mu     sync.Mutex
	strips map[string]contract.Strip
}

func newPublicBoard() *publicBoard {
	return &publicBoard{strips: map[string]contract.Strip{}}
}

func (b *publicBoard) Post(_ context.Context, strip contract.Strip) (bool, error) {
	if err := strip.Validate(); err != nil {
		return false, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if standing, held := b.strips[strip.FlightID]; held && standing.IssuedAt.After(strip.IssuedAt) {
		return false, nil
	}
	b.strips[strip.FlightID] = strip
	return true, nil
}

func (b *publicBoard) Withdraw(_ context.Context, flightID, clearanceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if standing, held := b.strips[flightID]; held && standing.ClearanceID == clearanceID {
		delete(b.strips, flightID)
	}
	return nil
}

func (b *publicBoard) Strip(_ context.Context, flightID string) (contract.Strip, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	strip, held := b.strips[flightID]
	return strip, held, nil
}

var ottawa = contract.Airport{
	ICAO: "CYOW", Name: "Ottawa", LatitudeDeg: 45.3225, LongitudeDeg: -75.6692,
	ElevationFt: 374, TransitionAltitudeFt: 18000,
}

func twoFields() contract.Airports {
	return contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch icao {
		case "CYOW":
			return ottawa, true, nil
		case "CYYZ":
			return contract.Airport{
				ICAO: "CYYZ", Name: "Toronto Pearson", LatitudeDeg: 43.6772,
				LongitudeDeg: -79.6306, TransitionAltitudeFt: 18000,
			}, true, nil
		}
		return contract.Airport{}, false, nil
	})
}

func ottawaPositions() contract.Stations {
	return contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		}, nil
	})
}

func ottawaAirspace() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		point := geo.At(latitude, longitude)
		if point.DistanceNM(ottawa.Position()) <= 25 &&
			altitudeFt <= 12000 {
			return contract.StationView{
				ID: "CYOW_TRACON", Facility: "CYOW", Name: "OTTAWA TERMINAL",
				Role: contract.RoleApproach, FrequencyHz: departureChannel,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})
}

// clearing is the Delivery position at Ottawa, writing to the shared board.
func clearing(t *testing.T, board contract.Strips, turns ...judgement) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(delivery.New(delivery.Dependencies{
		Model: &sequence{turns: append([]judgement{{
			Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
		}}, turns...)},
		Airports: twoFields(), Stations: ottawaPositions(), Strips: board,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CYOW_DEL", Facility: "CYOW", FrequencyHz: deliveryChannel})
	h.Tune(deliveryChannel).World(onTheGroundAtOttawa())
	return h
}

func onTheGroundAtOttawa() contract.WorldView {
	return contract.WorldView{
		ObservedAt: time.Date(2026, 1, 1, 11, 59, 58, 0, time.UTC),
		Ownship: contract.AircraftState{
			LatitudeDeg: ottawa.LatitudeDeg, LongitudeDeg: ottawa.LongitudeDeg, OnGround: true,
		},
	}
}

// working is the Departure position at Ottawa, reading the same board and
// importing nothing of Delivery's.
func workingDeparture(t *testing.T, board contract.Strips) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(departure.New(departure.Dependencies{
		Model: &sequence{turns: []judgement{{
			Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "5000"},
		}}},
		Airports: twoFields(), Airspace: ottawaAirspace(), Strips: board,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", FrequencyHz: departureChannel})
	h.Tune(departureChannel)
	return h
}

// squawkingOut puts the aircraft well outside the thirty miles the departure
// story covers, displaying a code.
func squawkingOut(code int) contract.WorldView {
	view := from(ottawa, 45, 60, 9000)
	view.Ownship.SquawkCode = code
	return view
}

// clearedAndHeard runs a clearance and the radio result that says the aircraft
// received it, which is when the strip goes on the board.
func clearedAndHeard(t *testing.T, del *scenario.Harness) delivery.Clearance {
	t.Helper()
	issued, err := del.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	_, err = del.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)
	var state delivery.State
	snapshot, err := del.State(context.Background())
	require.NoError(t, err)
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	require.NotNil(t, state.Clearance)
	return *state.Clearance
}

// The point of the whole thing. An aircraft too far out for the departure story
// checks in, and the code Delivery assigned identifies it (7110.65 5-3-1 b).
func TestTheCodeDeliveryAssignedIdentifiesTheAircraftAtDeparture(t *testing.T) {
	board := newPublicBoard()
	clearance := clearedAndHeard(t, clearing(t, board))

	dep := workingDeparture(t, board)
	code, err := strconv.Atoi(clearance.Squawk)
	require.NoError(t, err)
	dep.World(squawkingOut(code))

	identified, err := dep.Pilot(context.Background(), "departure, passing three thousand for five thousand")
	require.NoError(t, err)
	require.NotNil(t, identified.Transmission)
	assert.Contains(t, identified.Transmission.Text, "radar contact")

	var state departure.State
	snapshot, err := dep.State(context.Background())
	require.NoError(t, err)
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	assert.True(t, state.IdentifiedByCode)
	assert.Equal(t, 23000, state.ClearedAltitudeFt,
		"the level Delivery cleared, not the one the pilot reported")
	assert.Equal(t, 5000, state.ReportedAltitudeFt)
}

// A clearance the aircraft never received was never issued, and no later
// position may act as though it was.
func TestAClearanceTheRadioNeverDeliveredReachesNobody(t *testing.T) {
	board := newPublicBoard()
	del := clearing(t, board)
	issued, err := del.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	_, err = del.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)

	dep := workingDeparture(t, board)
	dep.World(squawkingOut(1541))
	said, err := dep.Pilot(context.Background(), "departure, passing three thousand for five thousand")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "say position",
		"there is no clearance to identify anybody by")
}

// An amendment replaces the same fact. A later position reading the old level
// would be working an aircraft to a clearance it no longer has.
func TestAnAmendedClearanceIsTheOneDepartureReads(t *testing.T) {
	board := newPublicBoard()
	del := clearing(t, board, judgement{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "15000"},
	})
	clearance := clearedAndHeard(t, del)

	del.Advance(time.Minute)
	amended, err := del.Pilot(context.Background(), "request one five thousand instead")
	require.NoError(t, err)
	require.NotNil(t, amended.Transmission)
	assert.Contains(t, amended.Transmission.Text, "amended clearance")
	_, err = del.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: amended.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)

	dep := workingDeparture(t, board)
	code, err := strconv.Atoi(clearance.Squawk)
	require.NoError(t, err)
	dep.World(squawkingOut(code))
	_, err = dep.Pilot(context.Background(), "departure, passing three thousand for five thousand")
	require.NoError(t, err)

	var state departure.State
	snapshot, err := dep.State(context.Background())
	require.NoError(t, err)
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	assert.Equal(t, 15000, state.ClearedAltitudeFt, "the clearance that stands, not the one it replaced")
}

// A cancelled clearance leaves the board, and the aircraft stops being one
// anybody downstream believes is departing.
func TestACancelledClearanceReachesNobodyEither(t *testing.T) {
	board := newPublicBoard()
	del := clearing(t, board, judgement{Intent: "cancel", Confidence: 0.95})
	clearance := clearedAndHeard(t, del)

	_, err := del.Pilot(context.Background(), "cancel our IFR")
	require.NoError(t, err)

	dep := workingDeparture(t, board)
	code, err := strconv.Atoi(clearance.Squawk)
	require.NoError(t, err)
	dep.World(squawkingOut(code))
	said, err := dep.Pilot(context.Background(), "departure, passing three thousand for five thousand")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "say position")
}
