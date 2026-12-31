package ground_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// standBook is an in-memory stand authority.
type standBook struct {
	mu    sync.Mutex
	holds map[string]contract.StandHold
}

func (b *standBook) Hold(_ context.Context, hold contract.StandHold) (contract.StandHold, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if standing, found := b.holds[hold.Key()]; found && standing.FlightID != hold.FlightID {
		return standing, false, nil
	}
	b.holds[hold.Key()] = hold
	return hold, true, nil
}

func (b *standBook) Release(_ context.Context, facility, stand, flightID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := (&contract.StandHold{Facility: facility, Stand: stand}).Key()
	if standing, found := b.holds[key]; found && standing.FlightID == flightID {
		delete(b.holds, key)
	}
	return nil
}

func (b *standBook) holder(stand string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.holds[(&contract.StandHold{Facility: "FAA-COMPLEX", Stand: stand}).Key()].FlightID
}

// gatedField is FAA-COMPLEX with three more gates, each published with what it
// takes: Gate 30 for jets up to code C, Gates 20 and 21 for heavies up to E.
func gatedField() contract.Surface {
	surface := faaComplex()
	gate := func(id, name, width string, classes []string, at [2]float64, joins string) {
		surface.Nodes = append(surface.Nodes, contract.SurfaceNode{
			ID: id, Kind: contract.SurfaceParking, Name: name, Width: width,
			Classes: classes, Operation: "airline", LatitudeDeg: at[0], LongitudeDeg: at[1],
		})
		surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: id, To: joins})
	}
	gate("G30", "Gate 30", "C", []string{"jets", "turboprops"}, [2]float64{39.0012, -104.0012}, "FAA_COMPLEX_A1")
	gate("G20", "Gate 20", "E", []string{"heavy", "jets"}, [2]float64{39.0042, -103.9948}, "FAA_COMPLEX_A2")
	gate("G21", "Gate 21", "E", []string{"heavy", "jets"}, [2]float64{39.0078, -103.9868}, "FAA_COMPLEX_A3")
	return surface
}

func gatedGround(t *testing.T, model contract.LanguageModel, book *standBook) *scenario.Harness {
	t.Helper()
	return gatedGroundHolding(t, model, book, nil)
}

// gatedGroundHolding is gatedGround with a shared surface authority.
func gatedGroundHolding(t *testing.T, model contract.LanguageModel, book *standBook, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	return gatedGroundIn(t, model, book, zones)
}

// gatedGroundIn is gatedGroundHolding with any stand authority.
func gatedGroundIn(t *testing.T, model contract.LanguageModel, book contract.Stands, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	surface := gatedField()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: model, Stations: stations(), Stands: book, Zones: zones,
		Surfaces: contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
			return surface, airport == "FAA-COMPLEX", nil
		}),
		Sizes: contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
			switch strings.ToUpper(designator) {
			case "A339":
				return contract.AircraftSize{WingspanFt: 210, Engine: "jet"}, true
			case "A319":
				return contract.AircraftSize{WingspanFt: 117.5, Engine: "jet"}, true
			}
			return contract.AircraftSize{}, false
		}),
		Wake: contract.WakeCategoriesFunc(func(_ context.Context, designator string) (contract.WakeCategory, bool) {
			switch strings.ToUpper(designator) {
			case "A339":
				return contract.WakeHeavy, true
			case "A319":
				return contract.WakeMedium, true
			}
			return "", false
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// landedAs is the aircraft clear of runway 25 after landing, of a type.
func landedAs(designator string) contract.WorldView {
	world := at("hold25")
	world.Ownship.AircraftType = designator
	return world
}

// A pilot who names no gate is given one the aircraft fits, without being asked
// which, and it is held so nobody else is sent there.
func TestAnArrivalWithNoGateIsGivenOneItFits(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.94, Slots: map[string]string{"destination": "gate"}},
	}}
	h := gatedGround(t, model, book)
	h.World(landedAs("A339"))

	given, err := h.Pilot(context.Background(), "ground, test one two three, request taxi to gate")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "taxi to Gate 21",
		"a code E heavy goes to the nearest code E heavy stand, never the code C one")
	assert.Equal(t, "flight-1", book.holder("Gate 21"))
	assert.Equal(t, "Gate 21", groundState(t, h).Stand)
}

// The smallest stand an aircraft fits comes first, so a narrowbody does not
// take a widebody's gate.
func TestASmallerAircraftIsGivenTheSmallerGate(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.94, Slots: map[string]string{"destination": "gate"}},
	}}
	h := gatedGround(t, model, book)
	h.World(landedAs("A319"))

	given, err := h.Pilot(context.Background(), "request taxi to gate")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "taxi to Gate 30")
}

// A named gate the aircraft does not fit is refused, and one that fits is
// given.
func TestANamedGateTooSmallIsRefusedWithOneThatFits(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	h := gatedGround(t, judging("taxi_request", 0.94, map[string]string{"destination": "gate 30"}), book)
	h.World(landedAs("A339"))

	result, err := h.Pilot(context.Background(), "request taxi to gate three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "Gate 30 is too small for your aircraft, taxi to Gate 21")
	assert.Empty(t, book.holder("Gate 30"))
}

// A gate another flight holds, or an aircraft is parked on, is occupied, and
// another is given.
func TestANamedGateSomebodyHasIsOccupied(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	_, _, err := book.Hold(context.Background(), contract.StandHold{
		Facility: "FAA-COMPLEX", Stand: "Gate 20", FlightID: "another",
	})
	require.NoError(t, err)
	h := gatedGround(t, judging("taxi_request", 0.94, map[string]string{"destination": "gate 20"}), book)
	h.World(landedAs("A339"))

	result, err := h.Pilot(context.Background(), "request taxi to gate two zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "Gate 20 is occupied, taxi to Gate 21")
	assert.Equal(t, "another", book.holder("Gate 20"))
	assert.Equal(t, "flight-1", book.holder("Gate 21"))

	parked := landedAs("A339")
	parked.Tracks = append(parked.Tracks, contract.Track{
		ID: "parked", OnGround: true, LatitudeDeg: 39.0078, LongitudeDeg: -103.9868,
	})
	other := gatedGround(t, judging("taxi_request", 0.94, map[string]string{"destination": "gate 21"}), &standBook{holds: map[string]contract.StandHold{}})
	other.World(parked)
	refused, err := other.Pilot(context.Background(), "request taxi to gate two one")
	require.NoError(t, err)
	require.NotNil(t, refused.Transmission)
	assert.Contains(t, refused.Transmission.Text, "Gate 21 is occupied, taxi to Gate 20")
}

func TestANamedGateThatFitsIsHeld(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	h := gatedGround(t, judging("taxi_request", 0.94, map[string]string{"destination": "gate 21"}), book)
	h.World(landedAs("A339"))

	result, err := h.Pilot(context.Background(), "request taxi to gate two one")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.True(t, strings.HasPrefix(result.Transmission.Text, "TEST123, taxi to Gate 21"), result.Transmission.Text)
	assert.Equal(t, "flight-1", book.holder("Gate 21"))
}

// replying is a model that returns exactly these texts in order, so a test can
// supply malformed replies.
type replying struct {
	texts []string
	said  int
}

func (r *replying) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	text := r.texts[min(r.said, len(r.texts)-1)]
	r.said++
	return contract.ModelResponse{RequestID: request.ID, Task: request.Task, Text: text}, nil
}

// A malformed second act does not discard a first act that parsed cleanly.
func TestABrokenSecondActDoesNotLoseTheGateRequest(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	model := &replying{texts: []string{
		"```json\n{\"intent\":\"taxi_request\",\"confidence\":0.95,\"slots\":{\"callsign\":\"test 123\",\"destination\":\"gate\"},\"also\":[{\"intent\":\"off_procedure\",\"confidence\":0.9,\"slots:{}}]}\n```",
	}}
	h := gatedGround(t, model, book)
	h.World(landedAs("A319"))

	given, err := h.Pilot(context.Background(), "Request a gate. I don't have one, test one two three")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "taxi to Gate")
	assert.NotContains(t, given.Transmission.Text, "say again")
}

// If the malformed act might have been an emergency, the turn is not trusted
// and the pilot is asked to say again.
func TestABrokenEmergencyBehindATaxiIsNotDropped(t *testing.T) {
	model := &replying{texts: []string{
		`{"intent":"taxi_request","confidence":0.94,"slots":{"destination":"gate"},"also":[{"intent":"distress","confidence":0.9,"slots:{}}]}`,
	}}
	h := gatedGround(t, model, &standBook{holds: map[string]contract.StandHold{}})
	h.World(landedAs("A319"))

	result, err := h.Pilot(context.Background(), "taxi to gate, and mayday")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
}

// A pilot asking to be assigned a gate is given one, not asked to name it.
func TestAPilotAskingToBeAssignedAGateIsGivenOne(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.94, Slots: map[string]string{"destination": "gate"}},
	}}
	h := gatedGround(t, model, book)
	h.World(landedAs("A319"))

	given, err := h.Pilot(context.Background(), "ground, test one two three, request taxi to gate")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "taxi to Gate")
	assert.NotContains(t, given.Transmission.Text, "stand by")
}

// A numbered gate the field does not publish is refused by name, and the
// aircraft is given one it fits.
func TestAGateTheFieldDoesNotPublishIsRefusedWithOneThatFits(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	h := gatedGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "gate 8"}), book)
	h.World(landedAs("A319"))

	result, err := h.Pilot(context.Background(), "request taxi to gate 8")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "there is no gate 8, taxi to Gate 30")
	assert.NotContains(t, result.Transmission.Text, "runway two five")
	assert.Equal(t, "flight-1", book.holder("Gate 30"))
}

// When no gate fits either, the answer is "unable" naming the place, never "say
// destination" and never a runway.
func TestAGateTheFieldDoesNotPublishWithNoneFreeIsUnable(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	for _, node := range gatedField().Nodes {
		if node.Kind != contract.SurfaceParking || node.Name == "" {
			continue
		}
		_, _, err := book.Hold(context.Background(), contract.StandHold{
			Facility: "FAA-COMPLEX", Stand: node.Name, FlightID: "another",
		})
		require.NoError(t, err)
	}
	h := gatedGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "gate 8"}), book)
	h.World(landedAs("A339"))

	result, err := h.Pilot(context.Background(), "request taxi to gate 8")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "unable taxi to gate 8")
}

// A place given in answer to "say destination" is the destination, even when
// the model files it as the origin.
func TestTheAnswerToSayDestinationIsTheDestination(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "terminal 9"}},
		{Intent: "taxi_detail", Confidence: 0.94, Slots: map[string]string{"origin": "gate 30"}},
	}}
	h := gatedGround(t, model, book)
	h.World(landedAs("A319"))

	asked, err := h.Pilot(context.Background(), "request taxi to terminal 9")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	require.Contains(t, asked.Transmission.Text, "say destination")

	given, err := h.Pilot(context.Background(), "Gate 30")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "taxi to Gate 30")
	assert.NotContains(t, given.Transmission.Text, "runway two five")
}

// When a session ends, its gate is released at once. Otherwise the hold would
// run to its expiry and refuse the gate to every later arrival.
func TestAnEndedSessionGivesItsGateBack(t *testing.T) {
	book := &standBook{holds: map[string]contract.StandHold{}}
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.94, Slots: map[string]string{"destination": "gate"}},
	}}
	h := gatedGround(t, model, book)
	h.World(landedAs("A339"))

	_, err := h.Pilot(context.Background(), "request taxi to gate")
	require.NoError(t, err)
	require.Equal(t, "flight-1", book.holder("Gate 21"))

	// Activation delivers a session end with no facility and no frequency.
	result, err := h.SessionEnded(context.Background(), "ai_left_the_bubble")
	require.NoError(t, err)
	assert.Equal(t, "ground_flight_session_ended", result.Outcome.NoActionReason)
	assert.Empty(t, book.holder("Gate 21"), "the gate goes back with the session")
}

// Ground chooses a gate the aircraft can be sent to now. With the lead-in to
// Gate 21 held by another aircraft's push, the heavy is given Gate 20, the next
// that fits, and Gate 21 is left unheld.
func TestAGateWhoseLeadInSomebodyHoldsIsNotTheOneChosen(t *testing.T) {
	ctx := context.Background()
	book := &standBook{holds: map[string]contract.StandHold{}}
	zones := newAuthority()
	pushing, err := zones.Reserve(ctx, contract.ZonesAlong("FAA-COMPLEX", "porter-277", "pushback",
		time.Now().Add(time.Hour), []string{"G21", "FAA_COMPLEX_A3"}))
	require.NoError(t, err)
	require.True(t, pushing.Granted)

	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.94, Slots: map[string]string{"destination": "gate"}},
	}}
	h := gatedGroundHolding(t, model, book, zones)
	h.World(landedAs("A339"))

	given, err := h.Pilot(ctx, "ground, test one two three, request taxi to gate")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "taxi to Gate 20")
	assert.NotContains(t, given.Transmission.Text, "hold position")
	assert.Equal(t, "flight-1", book.holder("Gate 20"))
	assert.Empty(t, book.holder("Gate 21"), "the gate it could not reach is not held")
	assert.Equal(t, "Gate 20", groundState(t, h).Stand)
}

// Where no gate can be reached now, the aircraft is given the best one and
// waits for its pavement, rather than being told there is no gate.
func TestWithEveryGateBlockedTheBestIsStillGiven(t *testing.T) {
	ctx := context.Background()
	book := &standBook{holds: map[string]contract.StandHold{}}
	zones := newAuthority()
	for _, lead := range [][]string{{"G21", "FAA_COMPLEX_A3"}, {"G20", "FAA_COMPLEX_A2"}, {"FAA_COMPLEX_NRAMP", "FAA_COMPLEX_A2"}, {"FAA_COMPLEX_GATE12", "FAA_COMPLEX_A1"}} {
		pushing, err := zones.Reserve(ctx, contract.ZonesAlong("FAA-COMPLEX", "pusher-"+lead[0], "pushback",
			time.Now().Add(time.Hour), lead))
		require.NoError(t, err)
		require.True(t, pushing.Granted)
	}
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.94, Slots: map[string]string{"destination": "gate"}},
	}}
	h := gatedGroundHolding(t, model, book, zones)
	h.World(landedAs("A339"))

	given, err := h.Pilot(ctx, "ground, test one two three, request taxi to gate")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "hold position")
	assert.Equal(t, "flight-1", book.holder("Gate 21"), "the best gate, held for when its pavement clears")
}
