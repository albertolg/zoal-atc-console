package contract_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A vector is worked out for where the aircraft is now. If the channel is busy
// until it stops being true, it must not be said.
func TestWordsThatStoppedBeingTrueAreNotSaid(t *testing.T) {
	given := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)

	// A transmission with no expiry never goes stale.
	permanent := &contract.Transmission{Text: "Squawk 2341."}
	assert.False(t, permanent.Stale(given.Add(time.Hour)))

	// A vector that stops being true at a stated moment.
	vector := &contract.Transmission{Text: "Turn left heading 270.", StaleAt: given.Add(time.Minute)}

	assert.False(t, vector.Stale(given), "said the moment it was worked out")
	assert.False(t, vector.Stale(given.Add(time.Minute)),
		"the moment it stops being true is still the moment it was true")
	assert.True(t, vector.Stale(given.Add(time.Minute+time.Nanosecond)))
	assert.True(t, vector.Stale(given.Add(10*time.Minute)))

	// A clock behind the expiry does not make the words stale.
	assert.False(t, vector.Stale(given.Add(-time.Hour)),
		"a console that was overtaken must not un-stale a vector")
}

// The runtime cannot judge whether a clearance is right, but it refuses an
// outcome that could not have come from the seat that sent it, that says
// nothing, or that does not say why it did nothing.
func TestAnOutcomeIsRefusedUnlessItCouldHaveComeFromTheSeatThatSentIt(t *testing.T) {
	tower := contract.RoleTower

	for _, test := range []struct {
		name    string
		outcome contract.Outcome
		role    contract.Role
		want    string
	}{
		{
			name: "a seat that does not exist",
			role: contract.Role("area 51"),
			want: `atc contract: unknown controller role "area 51"`,
		}, {
			// An event kind is namespaced by role, and the namespace says whose
			// state changed.
			name: "another seat's event",
			role: tower,
			outcome: contract.Outcome{Events: []contract.DomainEvent{
				{Kind: "center.sector_transferred", Payload: json.RawMessage(`{}`)},
			}},
			want: `atc contract: tower controller emitted foreign event "center.sector_transferred"`,
		}, {
			// An event that is not JSON could not be read back once committed.
			name: "an event that is not JSON",
			role: tower,
			outcome: contract.Outcome{Events: []contract.DomainEvent{
				{Kind: "tower.runway_changed", Payload: json.RawMessage(`{`)},
			}},
			want: `atc contract: event tower.runway_changed has invalid JSON payload`,
		}, {
			// A seat may transmit only as itself.
			name: "another seat's transmission",
			role: tower,
			outcome: contract.Outcome{Transmission: &contract.Transmission{
				ID: "turn-1:tx", Role: contract.RoleGround, Text: "Taxi to runway 24R.",
			}},
			want: `atc contract: tower controller emitted ground transmission`,
		}, {
			// The ID is what a repeat is deduplicated by.
			name: "words with no id",
			role: tower,
			outcome: contract.Outcome{Transmission: &contract.Transmission{
				Role: tower, Text: "Taxi to runway 24R.",
			}},
			want: `atc contract: transmission id and text are required`,
		}, {
			name: "words that say nothing",
			role: tower,
			outcome: contract.Outcome{Transmission: &contract.Transmission{
				ID: "turn-1:tx", Role: tower, Text: "   ",
			}},
			want: `atc contract: transmission id and text are required`,
		}, {
			// Saying something and recording that there was nothing to say
			// contradict each other.
			name: "a transmission and a reason for saying nothing",
			role: tower,
			outcome: contract.Outcome{
				Transmission:   &contract.Transmission{ID: "turn-1:tx", Role: tower, Text: "Roger."},
				NoActionReason: "already_cleared",
			},
			want: `atc contract: transmission and no-action reason are mutually exclusive`,
		}, {
			// A query needs something to read, and an ID to match the answer
			// to.
			name: "a query with nothing to read",
			role: tower,
			outcome: contract.Outcome{Queries: []contract.AircraftQuery{
				{ID: "turn-1:read"},
			}},
			want: `atc contract: an aircraft query needs an id and a dataref`,
		}, {
			// An empty outcome has to give a reason, so that it can be told
			// from a role that stopped working.
			name: "an outcome that decided nothing and says so never",
			role: tower,
			want: `atc contract: empty outcome needs an explicit no-action reason`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.EqualError(t, test.outcome.Validate(test.role), test.want)
		})
	}
}

// Any one effect makes a valid outcome: an event, words, a timer, coordination
// or an aircraft query.
func TestAnyDecisionAtAllIsAnOutcomeThatDecidedSomething(t *testing.T) {
	tower := contract.RoleTower

	for _, test := range []struct {
		name    string
		outcome contract.Outcome
	}{
		{"an event of its own", contract.Outcome{Events: []contract.DomainEvent{
			{Kind: "tower.runway_changed", Payload: json.RawMessage(`{"runway":"24R"}`)},
		}}},
		{"its own words", contract.Outcome{Transmission: &contract.Transmission{
			ID: "turn-1:tx", Role: tower, Text: "Wind 240 at 12.",
		}}},
		{"a timer of its own", contract.Outcome{Timers: []contract.TimerChange{
			{ID: "turn-1:timer", Kind: "readback_overdue"},
		}}},
		{"coordination with a neighbour", contract.Outcome{Coordination: []contract.CoordinationEffect{
			{Kind: "handoff", From: tower, To: contract.RoleDeparture},
		}}},
		{"a reading asked of the aircraft", contract.Outcome{Queries: []contract.AircraftQuery{
			{ID: "turn-1:read", Datarefs: []string{"sim/cockpit/autopilot/altitude"}},
		}}},
		{"a reason for saying nothing", contract.Outcome{NoActionReason: "nothing_to_do"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.NoError(t, test.outcome.Validate(tower))
		})
	}
}

// Text stays English because the readback check, the callsign check and the
// model read it. Spoken is what the cockpit says, and is empty where the seat
// has no words in the pilot's language; Text is then said.
func TestWhatIsSaidFallsBackToTheEnglishItWasWrittenIn(t *testing.T) {
	translated := &contract.Transmission{Text: "Climb and maintain flight level three eight zero.", Spoken: "Montez et maintenez le niveau de vol trois-huit-zéro."}
	assert.Equal(t, "Montez et maintenez le niveau de vol trois-huit-zéro.", translated.Said())

	nothing := &contract.Transmission{Text: "Climb and maintain flight level three eight zero."}
	assert.Equal(t, "Climb and maintain flight level three eight zero.", nothing.Said(),
		"a pilot with no French book hears English, not nothing")

	// Language describes only Spoken, so without Spoken it is ignored.
	english := &contract.Transmission{Text: "Roger.", Language: contract.LanguageFrench}
	assert.Equal(t, contract.LanguageEnglish, english.SaidIn())

	french := &contract.Transmission{Text: "Roger.", Spoken: "Reçu.", Language: contract.LanguageFrench}
	assert.Equal(t, contract.LanguageFrench, french.SaidIn())
}
