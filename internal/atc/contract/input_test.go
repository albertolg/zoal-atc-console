package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A role that has worked through turn four and is told the console has captured
// five is a role whose reminder would land on somebody mid-sentence, or on
// somebody who finished speaking while the model was still reading them. The
// count is taken where the audio is captured rather than where it is
// understood, which is the whole reason it exists: a pilot who read a taxi
// instruction back twelve seconds into a twenty-six second window was reminded
// to read it back at fourteen, because their answer was still being transcribed.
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
			// The turn this role worked is the last one it has heard. Nothing
			// has come in since.
			name:          "the same turn the role last worked",
			captured:      4,
			workedThrough: 4,
			answering:     false,
		}, {
			// The pilot keyed up again. Their words are somewhere between
			// captured and understood.
			name:          "the pilot keyed up again",
			captured:      5,
			workedThrough: 4,
			answering:     true,
		}, {
			// Several turns since: the role is badly behind, and still the
			// pilot has been talking.
			name:          "several turns since",
			captured:      9,
			workedThrough: 4,
			answering:     true,
		}, {
			// A console that was overtaken and replayed an older turn. Its
			// count going backwards does not make the pilot stop talking.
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

// spoke is one complete activation: one fact, named by its kind, about one
// aircraft, at one position. Every refusal below is that activation with one
// thing taken out or put in that should not have been.
func spoke() *contract.Input {
	return &contract.Input{
		EventID:    "turn-1",
		Kind:       contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "cyyz-ac21"},
		Station:    contract.StationView{ID: "CYYZ_T", Role: contract.RoleTower},
		Transcript: &contract.Transcript{Text: "N123AT reading back"},
	}
}

// One activation carries one fact. A turn that arrived with two of them is a
// turn the runtime stitched together out of two different moments, and a role
// deciding from it would be deciding from something that never happened. The
// payload also has to be the one its kind names: a pilot's words arriving as a
// timer is a timer that fired because a pilot spoke.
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
			// The station says which seat this is for, and a role that could
			// not name its own seat could not tell whether a frequency was
			// addressable.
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
			// Two facts is one turn stitched out of two moments.
			name: "two facts at once",
			wrong: func(input *contract.Input) {
				input.Delivery = &contract.DeliveryResult{TransmissionID: "turn-1:tx", Delivered: true}
			},
			want: `atc contract: input turn-1 has 2 payloads, want exactly one`,
		}, {
			// The right number of the wrong fact: a timer that fired because a
			// pilot spoke.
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

// Every kind in the family carries its own payload, and each is accepted on its
// own. A seat declares the ones it wants; the runtime refuses none of them.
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
