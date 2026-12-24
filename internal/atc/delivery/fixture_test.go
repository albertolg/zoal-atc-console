package delivery_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The channels these scenarios work. Ottawa publishes one of each, which is the
// ordinary case; Toronto publishes three Ground positions, which is the case a
// controller must not pick one out of.
const (
	deliveryChannel  contract.FrequencyHz = 121000000
	groundChannel    contract.FrequencyHz = 121900000
	departureChannel contract.FrequencyHz = 128175000
)

// observedAt is eight minutes before the harness clock, so the field's report
// is current. Weather that is too old to read is set explicitly per test.
var observedAt = time.Date(2026, 1, 1, 11, 52, 0, 0, time.UTC)

// The fields these scenarios clear aircraft between. CYND publishes no
// transition altitude, because most of the world's airports do not.
var fields = map[string]contract.Airport{
	"CYOW": {
		ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl", City: "Ottawa",
		LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, ElevationFt: 374,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
	},
	"CYYZ": {
		ICAO: "CYYZ", Name: "Toronto Lester B Pearson Intl", City: "Toronto",
		LatitudeDeg: 43.6772, LongitudeDeg: -79.6306, ElevationFt: 569,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
	},
	"CYND": {
		ICAO: "CYND", Name: "Gatineau-Ottawa Executive", City: "Gatineau",
		LatitudeDeg: 45.5217, LongitudeDeg: -75.5636, ElevationFt: 211,
	},
}

var positions = map[string][]contract.StationView{
	"CYOW": {
		{ID: "CYOW_DEL", Facility: "CYOW", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
		{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
		{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: 118800000},
		{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
	},
	// Three Ground positions and no Departure, so neither element can be named
	// by picking one.
	"CYYZ": {
		{ID: "CYYZ_DEL", Facility: "CYYZ", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
		{ID: "CYYZ_GND", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121650000},
		{ID: "CYYZ_GND_2", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121750000},
		{ID: "CYYZ_GND_3", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 119100000},
	},
	// A field with a Delivery position and nobody to taxi anybody.
	"CYND": {
		{ID: "CYND_DEL", Facility: "CYND", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
	},
}

func airports() contract.Airports {
	return contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		airport, found := fields[strings.ToUpper(strings.TrimSpace(icao))]
		return airport, found, nil
	})
}

func stations() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		return positions[strings.ToUpper(strings.TrimSpace(icao))], nil
	})
}

// reporting is a field with an observation on it. Ottawa reports in inches,
// which is what a controller there says.
func reporting(at time.Time) contract.Weather {
	return contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
		if strings.ToUpper(station) != "CYOW" {
			return contract.Observation{}, false, nil
		}
		return contract.Observation{
			Station: "CYOW", ObservedAt: at,
			Wind:          contract.Wind{DirectionDeg: 250, SpeedKts: 8},
			AltimeterInHg: 29.92, AltimeterHPa: 1013.2, AltimeterUnit: contract.PressureInHg,
		}, true, nil
	})
}

// judging is a model that reads every transmission the same way, so the
// scenarios exercise Delivery's policy rather than a language model.
func judging(kind string, confidence float64, slots map[string]string) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if reply, answered := answerReadback(request, readBackCorrectly()); answered {
			return reply, nil
		}
		body, err := json.Marshal(actsOf(judgementStub{kind, confidence, orEmpty(slots)}))
		if err != nil {
			return contract.ModelResponse{}, err
		}
		return contract.ModelResponse{
			RequestID: request.ID, Task: request.Task, Text: string(body),
			Provider: "test", Model: "fixed", CompletedAt: time.Now(),
		}, nil
	})
}

func orEmpty(slots map[string]string) map[string]string {
	if slots == nil {
		return map[string]string{}
	}
	return slots
}

// speaking lets one scenario feed several different transmissions in sequence,
// which is what a whole-Delivery scenario needs: a request, then a readback.
type speaking struct {
	turns []judgementStub
	spoke int
	// readback is what the shared readback check concludes for this scenario.
	// Unset means the pilot read it back correctly.
	readback readbackVerdict
	// checked is every prompt the shared readback check was asked, so a
	// scenario can see what Delivery held the pilot's words against.
	checked []string
}

type judgementStub struct {
	Intent     string            `json:"intent"`
	Confidence float64           `json:"confidence"`
	Slots      map[string]string `json:"slots"`
}

// actsOf is the schema the production parser reads: the act a controller deals
// with first at the top level, and anything else the pilot said in the same
// breath under "also". Most scenarios hand it one, which is what a pilot saying
// one thing looks like — and produces exactly the object the single-intent
// schema used to.
func actsOf(said ...judgementStub) map[string]any {
	if len(said) == 0 {
		return map[string]any{}
	}
	first := said[0]
	first.Slots = orEmpty(first.Slots)
	body := map[string]any{
		"intent": first.Intent, "confidence": first.Confidence, "slots": first.Slots,
	}
	if len(said) > 1 {
		// Slots only where there is something to put in them, which is what the
		// prompt asks for: told to write an empty object here the real model
		// produces broken JSON.
		rest := make([]map[string]any, 0, len(said)-1)
		for _, act := range said[1:] {
			entry := map[string]any{"intent": act.Intent, "confidence": act.Confidence}
			if len(act.Slots) > 0 {
				entry["slots"] = act.Slots
			}
			rest = append(rest, entry)
		}
		body["also"] = rest
	}
	return body
}

func (s *speaking) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if reply, answered := answerReadback(request, s.readback); answered {
		s.checked = append(s.checked, request.Prompt)
		return reply, nil
	}
	if s.spoke >= len(s.turns) {
		return contract.ModelResponse{}, fmt.Errorf("scenario spoke more times than it planned for")
	}
	turn := s.turns[s.spoke]
	turn.Slots = orEmpty(turn.Slots)
	s.spoke++
	body, err := json.Marshal(actsOf(turn))
	if err != nil {
		return contract.ModelResponse{}, err
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: string(body),
		Provider: "test", Model: "sequence", CompletedAt: time.Now(),
	}, nil
}

// ottawa is a Delivery controller working CYOW, with the dataset, the position
// directory and the field's own weather in front of it.
func ottawa(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
	})
}

// working is a Delivery controller at any field, with whatever ports the
// scenario wants it to have.
//
// The aircraft starts on the ground at that field, because that is where a
// departure clearance is asked for and Delivery now checks. A scenario about an
// aircraft somewhere else, or about a console that cannot see where it is, says
// so with World.
func working(t *testing.T, facility, station string, deps delivery.Dependencies) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(delivery.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: station, Facility: facility, FrequencyHz: deliveryChannel})
	h.Tune(deliveryChannel)
	if field, known := fields[strings.ToUpper(strings.TrimSpace(facility))]; known {
		h.World(onTheGroundAt(field.LatitudeDeg, field.LongitudeDeg))
	}
	return h
}

// harnessClock is the moment every scenario starts at, so a report can be given
// an age rather than a timestamp.
var harnessClock = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// onTheGroundAt is a current ownship report from a point on the surface.
func onTheGroundAt(latitude, longitude float64) contract.WorldView {
	return reportedAt(latitude, longitude, true, 2*time.Second)
}

// airborneOver is the same aircraft, flying.
func airborneOver(latitude, longitude float64) contract.WorldView {
	return reportedAt(latitude, longitude, false, 2*time.Second)
}

// reportedAt is one ownship report, however old the scenario wants it to be.
func reportedAt(latitude, longitude float64, onGround bool, age time.Duration) contract.WorldView {
	return contract.WorldView{
		ObservedAt: harnessClock.Add(-age),
		Ownship: contract.AircraftState{
			LatitudeDeg: latitude, LongitudeDeg: longitude, OnGround: onGround,
		},
	}
}

func deliveryState(t *testing.T, h *scenario.Harness) delivery.State {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state delivery.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	return state
}

// squawking puts a transponder code on the aircraft, which is the only world
// fact Delivery watches.
func squawking(code int) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{OnGround: true, SquawkCode: code}}
}

// spokenDigits is the test's own copy of how a code is said, so an assertion
// about a derived beacon code does not have to hard-code the derivation.
func spokenDigits(value string) string {
	words := map[rune]string{
		'0': "zero", '1': "one", '2': "two", '3': "three", '4': "four",
		'5': "five", '6': "six", '7': "seven", '8': "eight", '9': "niner",
	}
	var spoken []string
	for _, char := range value {
		spoken = append(spoken, words[char])
	}
	return strings.Join(spoken, " ")
}

// readbackWindow mirrors the package's own readback window, so a scenario can
// step past a deadline the controller set for itself.
const readbackWindow = 30 * time.Second

// correctReadback is the pilot repeating a clearance the way it was issued. It
// is built after the fact because the code is derived from the flight: a
// scenario does not know it until the controller has issued it.
func correctReadback(clearance delivery.Clearance) judgementStub {
	slots := map[string]string{"squawk": clearance.Squawk}
	if clearance.AltitudeFt > 0 {
		slots["altitude_ft"] = strconv.Itoa(clearance.AltitudeFt)
	}
	return judgementStub{Intent: "readback", Confidence: 0.95, Slots: slots}
}

// rejectedElement is what a correction said the pilot got wrong, read from the
// controller's own record of it rather than from the words it chose.
func rejectedElement(t *testing.T, result atcruntime.Result) string {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.readback_rejected" {
			continue
		}
		var payload struct {
			Element string `json:"element"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Element
	}
	return ""
}

// issuedClearance runs one clearance request and returns what was said.
func issuedClearance(t *testing.T, h *scenario.Harness, text string) (string, delivery.Clearance) {
	t.Helper()
	result, err := h.Pilot(context.Background(), text)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	return result.Transmission.Text, *state.Clearance
}
