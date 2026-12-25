package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A turn is counted when the audio is captured, not when it is understood, so a
// role can tell that the pilot is already answering while the words are still
// being transcribed, and does not remind them.
func TestAPilotIsAnsweringOnlyOnceTheyHaveSpokenAgain(t *testing.T) {
	for _, test := range []struct {
		name          string
		captured      uint64
		workedThrough uint64
		answering     bool
	}{
		{
			name:          "the pilot has said nothing at all",
			captured:      0,
			workedThrough: 0,
			answering:     false,
		}, {
			// Nothing has come in since the turn this role worked.
			name:          "the same turn the role last worked",
			captured:      4,
			workedThrough: 4,
			answering:     false,
		}, {
			// The pilot keyed up again, and the words are not understood yet.
			name:          "the pilot keyed up again",
			captured:      5,
			workedThrough: 4,
			answering:     true,
		}, {
			// The role is several turns behind.
			name:          "several turns since",
			captured:      9,
			workedThrough: 4,
			answering:     true,
		}, {
			// A count behind the role's own comes from an older turn replayed,
			// and is not a pilot answering.
			name:          "a count behind the turn the role worked",
			captured:      3,
			workedThrough: 4,
			answering:     false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := &contract.Input{Flight: contract.FlightView{ID: "cyyz-ac21"}}
			input.Flight.TurnsCaptured = test.captured
			assert.Equal(t, test.answering, input.PilotIsAnswering(test.workedThrough))
		})
	}
}

// spoke is one complete, valid activation. Each refusal below breaks one thing
// in it.
func spoke() *contract.Input {
	return &contract.Input{
		EventID:    "turn-1",
		Kind:       contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "cyyz-ac21"},
		Station:    contract.StationView{ID: "CYYZ_T", Role: contract.RoleTower},
		Transcript: &contract.Transcript{Text: "N123AT reading back"},
	}
}

// One activation carries exactly one fact, and the payload has to be the one
// its kind names.
func TestAnActivationCarriesExactlyTheOneFactItsKindNames(t *testing.T) {
	for _, test := range []struct {
		name  string
		wrong func(input *contract.Input)
		want  string
	}{
		{
			name:  "an activation with no identity",
			wrong: func(input *contract.Input) { input.EventID = "" },
			want:  `atc contract: input event id is required`,
		}, {
			name:  "a kind the runtime does not publish",
			wrong: func(input *contract.Input) { input.Kind = "pilot_sang" },
			want:  `atc contract: unknown input kind "pilot_sang"`,
		}, {
			name:  "an activation about nobody",
			wrong: func(input *contract.Input) { input.Flight.ID = "" },
			want:  `atc contract: flight id is required`,
		}, {
			// The station says which seat this is for.
			name:  "an activation from no position",
			wrong: func(input *contract.Input) { input.Station.Role = "area 51" },
			want:  `atc contract: unknown controller role "area 51"`,
		}, {
			name: "no fact at all",
			wrong: func(input *contract.Input) {
				input.Kind = contract.InputTimerFired
				input.Transcript = nil
			},
			want: `atc contract: input turn-1 has 0 payloads, want exactly one`,
		}, {
			// Two facts belong in two activations.
			name: "two facts at once",
			wrong: func(input *contract.Input) {
				input.Delivery = &contract.DeliveryResult{TransmissionID: "turn-1:tx", Delivered: true}
			},
			want: `atc contract: input turn-1 has 2 payloads, want exactly one`,
		}, {
			// One payload, but of another kind.
			name:  "the right number of the wrong fact",
			wrong: func(input *contract.Input) { input.Kind = contract.InputTimerFired },
			want:  `atc contract: input turn-1 payload does not match kind timer_fired`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := spoke()
			test.wrong(input)
			assert.EqualError(t, input.Validate(), test.want)
		})
	}
}

// Every kind is accepted with its own payload.
func TestEveryKindItsOwnFactIsAccepted(t *testing.T) {
	for _, test := range []struct {
		name string
		kind contract.InputKind
		fill func(input *contract.Input)
	}{
		{"a pilot spoke", contract.InputPilotTranscript,
			func(input *contract.Input) { input.Transcript = &contract.Transcript{Text: "N123AT"} }},
		{"the world changed", contract.InputWorldChanged,
			func(input *contract.Input) { input.WorldEvent = &contract.WorldEvent{Kind: "runway_in_use"} }},
		{"a deadline came due", contract.InputTimerFired,
			func(input *contract.Input) { input.Timer = &contract.TimerEvent{ID: "turn-1:timer"} }},
		{"a neighbour coordinated", contract.InputCoordination,
			func(input *contract.Input) {
				input.Coordination = &contract.CoordinationEvent{From: contract.RoleTower}
			}},
		{"words reached the air", contract.InputDeliveryResult,
			func(input *contract.Input) { input.Delivery = &contract.DeliveryResult{TransmissionID: "turn-1:tx"} }},
		{"the aircraft read a dataref", contract.InputAircraftReading,
			func(input *contract.Input) { input.Reading = &contract.AircraftReading{ID: "turn-1:read"} }},
		{"somebody asked for the menu", contract.InputMenuWanted,
			func(input *contract.Input) { input.MenuWanted = &contract.MenuWanted{} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := spoke()
			input.Kind = test.kind
			input.Transcript = nil
			test.fill(input)
			assert.NoError(t, input.Validate())
		})
	}
}
