package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func TestACentreMaydayIsAnswered(t *testing.T) {
	h := identified(t,
		judgementStub{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "smoke in the cabin"}},
		judgementStub{Intent: "off_procedure", Confidence: 0.9},
	)
	result, err := h.Pilot(context.Background(), "mayday mayday, smoke in the cabin")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say intentions.", result.Transmission.Text)

	later, err := h.Pilot(context.Background(), "it is getting worse")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.NotContains(t, later.Transmission.Text, "stand by")
}

// Wanting to land at the destination, the aircraft goes to its Approach.
func TestACentreEmergencyLandingIsHandedToTheFieldsApproach(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure", "airport": "CYHM"}},
	}}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: torontoAirspace(), Strips: filedTo("DCT TUKIR Q806 ILUSI TICAT1"),
		Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(near(40, 12000))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "mayday mayday, engine failure, request Hamilton")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "TEST123, roger mayday, proceed direct ")
	require.NotEmpty(t, result.Coordination)
	assert.Equal(t, contract.RoleApproach, result.Coordination[0].To)
}

// ottawa is where filedTo's flight was cleared from.
var ottawa = contract.Airport{ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl", City: "Ottawa",
	LatitudeDeg: 45.3225, LongitudeDeg: -75.6692}

// returning is a centre working filedTo's flight, out of Ottawa for Hamilton,
// that knows both fields and both fields' positions.
func returning(t *testing.T, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	return returningTo(t, 135150000, turns...)
}

// returningTo is returning with Ottawa's approach on a channel of the test's
// choosing: the centre's own, for a handoff that changes no channel.
func returningTo(t *testing.T, approach contract.FrequencyHz, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	airports := contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		if icao == "CYOW" {
			return ottawa, true, nil
		}
		return fields().Airport(ctx, icao)
	})
	stations := contract.StationsFunc(func(ctx context.Context, airportID string) ([]contract.StationView, error) {
		if airportID == "CYOW" {
			return []contract.StationView{{ID: "CYOW_APP", Facility: "CYOW", Name: "Ottawa Terminal APP",
				Role: contract.RoleApproach, FrequencyHz: approach}}, nil
		}
		return published().At(ctx, airportID)
	})
	model := &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, turns...)}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: torontoAirspace(), Strips: filedTo("DCT TUKIR Q806 ILUSI TICAT1"),
		Airports: airports, Stations: stations,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: ottawa.LatitudeDeg + 40.0/60, LongitudeDeg: ottawa.LongitudeDeg,
		AltitudeFtMSL: 12000, HeadingDeg: 270, GroundspeedKts: 300}})
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)
	return h
}

// Climbing out of Toronto for La Guardia, ACA252 declared a mayday and asked
// for vectors back to "Toronto International Airport", and was told to contact
// New York Approach: the name was not an identifier, so the centre fell back to
// the destination. A name is the field it names.
func TestACentreMaydayReturningToTheFieldItNamedGoesThere(t *testing.T) {
	h := returning(t, judgementStub{Intent: "distress", Confidence: 0.98,
		Slots: map[string]string{"problem": "Mayday", "airport": "Ottawa International Airport"}})

	result, err := h.Pilot(context.Background(), "mayday mayday, request vectors back to Ottawa International Airport")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Ottawa Terminal one three five point one five")
	require.NotEmpty(t, result.Coordination)
	assert.Equal(t, "CYOW_APP", result.Coordination[0].StationID)
}

// "Back to departure" is the field the flight left.
func TestACentreMaydayBackToDepartureIsTheFieldItLeft(t *testing.T) {
	h := returning(t, judgementStub{Intent: "distress", Confidence: 0.98,
		Slots: map[string]string{"airport": "departure"}})

	result, err := h.Pilot(context.Background(), "mayday mayday, we need to go back to departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Ottawa Terminal")
}

// A field named that is neither end of the flight is asked for, never
// replaced by the destination.
func TestACentreMaydayToAnAirportItCannotPlaceAsksForIt(t *testing.T) {
	h := returning(t, judgementStub{Intent: "distress", Confidence: 0.98,
		Slots: map[string]string{"airport": "Montreal"}})

	result, err := h.Pilot(context.Background(), "mayday mayday, request Montreal")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, say airport.", result.Transmission.Text)
	assert.Empty(t, result.Coordination)
}

// Over Pueblo on 7 December DAL1561 lost both engines and said where it was
// going in the first breath, and was asked its intentions, its airport and its
// intentions again until it was on the ground (C101). These are the recorded
// readings of its three calls.
var pueblo = contract.Airport{ICAO: "KPUB", Name: "Pueblo Memorial", City: "Pueblo",
	LatitudeDeg: 38.2891, LongitudeDeg: -104.4966, ElevationFt: 4729,
	Procedures: []contract.Procedure{{Kind: contract.ProcedureApproach}}}

var brokenBow = contract.Airport{ICAO: "KBUB", Name: "Broken Bow Muni", City: "Broken Bow",
	LatitudeDeg: 41.4365, LongitudeDeg: -99.6422}

func overPueblo(t *testing.T, at contract.AircraftState, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	return overPuebloHeardBy(t, at,
		&speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, turns...)})
}

func overPuebloHeardBy(t *testing.T, at contract.AircraftState, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return overPuebloWith(t, at, center.Dependencies{Model: model})
}

// overPuebloWith adds Pueblo's record and positions to what a scenario holds.
func overPuebloWith(t *testing.T, at contract.AircraftState, deps center.Dependencies) *scenario.Harness {
	t.Helper()
	airports := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch icao {
		case "KPUB":
			return pueblo, true, nil
		case "KBUB":
			return brokenBow, true, nil
		}
		return contract.Airport{}, false, nil
	})
	stations := contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "KPUB" {
			return nil, nil
		}
		return []contract.StationView{{ID: "KPUB_APP", Facility: "KPUB", Name: "Pueblo Approach",
			Role: contract.RoleApproach, FrequencyHz: 120100000}}, nil
	})
	deps.Airports, deps.Stations = airports, stations
	h, err := scenario.New(center.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "KZDV_CTR", Facility: "KZDV", Name: "DENVER", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(contract.WorldView{Ownship: at})
	_, err = h.Pilot(context.Background(), "Denver center, test one two three with you")
	require.NoError(t, err)
	return h
}

var gliding = contract.AircraftState{LatitudeDeg: 38.0699, LongitudeDeg: -104.3278,
	AltitudeFtMSL: 7300, HeadingDeg: 350, GroundspeedKts: 220}

var bothEngines = judgementStub{Intent: "distress", Confidence: 0.98,
	Slots: map[string]string{"problem": "engine fire both engines"},
	Also:  []judgementStub{{Intent: "direct_request", Confidence: 0.93, Slots: map[string]string{"fix": "KPUB"}}}}

const bothEnginesSaid = "Mayday, Mayday, Mayday, Delta 1561 requesting direct KPUB, engine fire both engines."

func TestACentreMaydayAskingDirectToAnAirportIsSentThere(t *testing.T) {
	h := overPueblo(t, gliding, bothEngines)
	result, err := h.Pilot(context.Background(), bothEnginesSaid)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, cleared direct Pueblo airport, eleven o'clock, one five miles, "+
		"contact Pueblo Approach one two zero point one.", result.Transmission.Text)
	require.NotEmpty(t, result.Coordination)
	assert.Equal(t, "KPUB_APP", result.Coordination[0].StationID)
	assert.Equal(t, "KPUB", centerState(t, h).Emergency.Airport)
}

// Too far out to be heard on the field's frequency, the aircraft is sent there
// and kept, and handed over when it is close enough.
func TestACentreMaydayFarFromItsFieldIsKeptUntilTheFieldCanHearIt(t *testing.T) {
	far := gliding
	far.LatitudeDeg, far.AltitudeFtMSL = 36.5, 38000
	h := overPueblo(t, far, bothEngines)
	result, err := h.Pilot(context.Background(), bothEnginesSaid)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger mayday, cleared direct Pueblo airport")
	assert.NotContains(t, result.Transmission.Text, "contact")
	assert.Empty(t, result.Coordination)

	h.World(contract.WorldView{Ownship: gliding})
	closer, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotEmpty(t, closer.Coordination)
	assert.Equal(t, "KPUB_APP", closer.Coordination[0].StationID)
}

// The identifier as the cockpit's recogniser wrote it, with nothing held.
func TestACentreAnswerToSayAirportWithALetterTooManyIsTheFieldCloseBy(t *testing.T) {
	h := overPueblo(t, gliding,
		judgementStub{Intent: "distress", Confidence: 0.98, Slots: map[string]string{"problem": "engine fire"}},
		judgementStub{Intent: "landing_request", Confidence: 0.93, Slots: map[string]string{"airport": "KUPU"}})
	asked, err := h.Pilot(context.Background(), "mayday mayday mayday, engine fire")
	require.NoError(t, err)
	assert.Equal(t, "TEST123, roger mayday, say intentions.", asked.Transmission.Text)

	result, err := h.Pilot(context.Background(), "Landing K-U-P-U-B.")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger, cleared direct Pueblo airport")
}

// Spelled, and read as nothing procedural: the letters are the pilot's.
func TestACentreFieldSpelledInAnEmergencyIsRead(t *testing.T) {
	h := overPueblo(t, gliding,
		judgementStub{Intent: "distress", Confidence: 0.98, Slots: map[string]string{"problem": "engine fire"}},
		judgementStub{Intent: "off_procedure", Confidence: 0.82})
	_, err := h.Pilot(context.Background(), "mayday mayday mayday, engine fire")
	require.NoError(t, err)
	result, err := h.Pilot(context.Background(), "Kilo, Papa, Uniform, Bravo.")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared direct Pueblo airport")
}

// One letter from where it is already going, and 300 miles away: Pueblo.
func TestACentreFieldOneLetterFromTheOneHeldIsTheOneHeld(t *testing.T) {
	far := gliding
	far.LatitudeDeg = 37
	h := overPueblo(t, far, bothEngines, judgementStub{Intent: "off_procedure", Confidence: 0.82})
	_, err := h.Pilot(context.Background(), bothEnginesSaid)
	require.NoError(t, err)
	result, err := h.Pilot(context.Background(), "Kilo, Bravo, Uniform, Bravo.")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared direct Pueblo airport")
	assert.NotContains(t, result.Transmission.Text, "Broken Bow")
}

// Off its level, asked about it, and answering with a mayday that says the
// altitude: that is the mayday, and not an answer to be given a level for.
func TestACentreMaydaySayingAnAltitudeIsNotAnsweredWithALevel(t *testing.T) {
	h := atThreeSixZero(t, judgementStub{Intent: "distress", Confidence: 0.98,
		Slots: map[string]string{"problem": "dual engine failure", "altitude_ft": "20000"}})
	asked, err := h.World(westbound(33000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, asked.Transmission.Text, "verify assigned altitude")

	h.World(westbound(20000))
	result, err := h.Pilot(context.Background(), "mayday mayday mayday, dual engine failure, passing flight level two zero zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say intentions.", result.Transmission.Text)
}

// aroundPueblo is a ranch strip under the aircraft, and Pueblo beyond it.
func aroundPueblo(turns ...judgementStub) center.Dependencies {
	return aroundPuebloHeardBy(&speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, turns...)})
}

func aroundPuebloHeardBy(model contract.LanguageModel) center.Dependencies {
	return center.Dependencies{
		Model: model,
		Nearby: contract.NearbyAirportsFunc(func(context.Context, geo.Point, float64) ([]contract.NearbyAirport, error) {
			return []contract.NearbyAirport{
				{ICAO: "CO12", Name: "Pueblo Ranch", DistanceNM: 2}, {ICAO: "KPUB", Name: "Pueblo Memorial", DistanceNM: 15},
			}, nil
		}),
		Surfaces: contract.SurfacesFunc(func(_ context.Context, icao string) (contract.Surface, bool, error) {
			miles := 0.4
			if icao == "KPUB" {
				miles = 1.7
			}
			return contract.Surface{Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
				{Ident: "18", LatitudeDeg: 38, LongitudeDeg: -104}, {Ident: "36", LatitudeDeg: 38 - miles/60, LongitudeDeg: -104},
			}}}}, true, nil
		}),
	}
}

// Nobody said where, so the nearest field that can take the aircraft is
// offered: not the strip it is over. Taking it goes there (#1387).
func TestACentreMaydayWithNoFieldIsOfferedTheNearestThatCanTakeIt(t *testing.T) {
	h := overPuebloWith(t, gliding, aroundPueblo(
		judgementStub{Intent: "distress", Confidence: 0.98, Slots: map[string]string{"problem": "engine fire"}},
		judgementStub{Intent: "landing_request", Confidence: 0.93}))
	offered, err := h.Pilot(context.Background(), "mayday mayday mayday, engine fire")
	require.NoError(t, err)
	require.NotNil(t, offered.Transmission)
	assert.Equal(t, "TEST123, roger mayday, nearest suitable airport is Pueblo airport, eleven o'clock, one five miles, "+
		"say intentions.", offered.Transmission.Text)
	assert.Empty(t, offered.Coordination, "an offer sends nobody anywhere")

	taken, err := h.Pilot(context.Background(), "affirm, we'll take that")
	require.NoError(t, err)
	require.NotNil(t, taken.Transmission)
	assert.Contains(t, taken.Transmission.Text, "cleared direct Pueblo airport")
}

// A pan-pan is asked, not offered a field.
func TestACentrePanPanIsNotOfferedAField(t *testing.T) {
	h := overPuebloWith(t, gliding, aroundPueblo(
		judgementStub{Intent: "urgency", Confidence: 0.98, Slots: map[string]string{"problem": "sick passenger"}}))
	result, err := h.Pilot(context.Background(), "pan pan, pan pan, sick passenger")
	require.NoError(t, err)
	assert.NotContains(t, result.Transmission.Text, "nearest")
}

// A name is matched to a field close by that is neither end of the flight.
func TestACentreFieldCloseByCalledByItsNameIsFound(t *testing.T) {
	h := overPuebloWith(t, gliding, aroundPueblo(judgementStub{Intent: "distress", Confidence: 0.98,
		Slots: map[string]string{"problem": "engine fire", "airport": "Pueblo Memorial"}}))
	result, err := h.Pilot(context.Background(), "mayday mayday, engine fire, landing Pueblo Memorial")
	require.NoError(t, err)
	assert.Contains(t, result.Transmission.Text, "cleared direct Pueblo airport")
	assert.Equal(t, "KPUB", centerState(t, h).Emergency.Airport)
}

// A mayday made to Departure is still one, to the same field, at the centre.
func TestACentreKeepsAnEmergencyDepartureHandedIt(t *testing.T) {
	h := overPueblo(t, gliding)
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter,
		Payload: []byte(`{"emergency":"distress","problem":"engine failure","emergencyAirport":"KPUB"}`),
	})
	require.NoError(t, err)
	require.NotNil(t, centerState(t, h).Emergency)
	assert.Equal(t, "KPUB", centerState(t, h).Emergency.Airport)
}
