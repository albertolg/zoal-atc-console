package contract_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A vector turned from where the aircraft was is true when it is given and
// false a minute later, and the channel it was queued on may not be free until
// then. Saying it afterwards is worse than not saying it: the aircraft turns
// toward a heading that has already moved.
func TestWordsThatStoppedBeingTrueAreNotSaid(t *testing.T) {
	given := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)

	// Every answer to a pilot is words that stay true, so it has no expiry and
	// is never stale however long the channel is busy.
	permanent := &contract.Transmission{Text: "Squawk 2341."}
	assert.False(t, permanent.Stale(given.Add(time.Hour)))

	// A vector that stops being true at a stated moment.
	vector := &contract.Transmission{Text: "Turn left heading 270.", StaleAt: given.Add(time.Minute)}

	assert.False(t, vector.Stale(given), "said the moment it was worked out")
	assert.False(t, vector.Stale(given.Add(time.Minute)),
		"the moment it stops being true is still the moment it was true")
	assert.True(t, vector.Stale(given.Add(time.Minute+time.Nanosecond)))
	assert.True(t, vector.Stale(given.Add(10*time.Minute)))

	// A clock behind the moment the words were worked out is not a way for
	// words to be true when they are not.
	assert.False(t, vector.Stale(given.Add(-time.Hour)),
		"a console that was overtaken must not un-stale a vector")
}

// The runtime is the only thing between a controller and the effects it
// decides. It cannot ask whether a clearance was right, but it can refuse one
// that could not have come from the seat that sent it, one that says nothing,
// and one that claims to have decided without deciding.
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
			// An event kind is namespaced by role, and the namespace is what
			// says which seat's state changed. A tower emitting center's
			// events would have center's readers act on tower's reasons.
			name: "another seat's event",
			role: tower,
			outcome: contract.Outcome{Events: []contract.DomainEvent{
				{Kind: "center.sector_transferred", Payload: json.RawMessage(`{}`)},
			}},
			want: `atc contract: tower controller emitted foreign event "center.sector_transferred"`,
		}, {
			// A payload that is not JSON is an event no reader can act on,
			// and it is committed before any of them read it.
			name: "an event that is not JSON",
			role: tower,
			outcome: contract.Outcome{Events: []contract.DomainEvent{
				{Kind: "tower.runway_changed", Payload: json.RawMessage(`{`)},
			}},
			want: `atc contract: event tower.runway_changed has invalid JSON payload`,
		}, {
			// Words are put on a frequency by the seat holding it. A
			// transmission from another role would be said by a console with
			// no authority to say it.
			name: "another seat's transmission",
			role: tower,
			outcome: contract.Outcome{Transmission: &contract.Transmission{
				ID: "turn-1:tx", Role: contract.RoleGround, Text: "Taxi to runway 24R.",
			}},
			want: `atc contract: tower controller emitted ground transmission`,
		}, {
			// Words with nothing to identify them cannot be deduplicated, and
			// words that are only whitespace are nothing said at all.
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
			// are two different decisions, and a seat that made both has not
			// decided which one it made.
			name: "a transmission and a reason for saying nothing",
			role: tower,
			outcome: contract.Outcome{
				Transmission:   &contract.Transmission{ID: "turn-1:tx", Role: tower, Text: "Roger."},
				NoActionReason: "already_cleared",
			},
			want: `atc contract: transmission and no-action reason are mutually exclusive`,
		}, {
			// A query with nothing to read is an aircraft asked to send
			// nothing back, and one with no id is an answer nobody can match
			// to the aircraft it was asked of.
			name: "a query with nothing to read",
			role: tower,
			outcome: contract.Outcome{Queries: []contract.AircraftQuery{
				{ID: "turn-1:read"},
			}},
			want: `atc contract: an aircraft query needs an id and a dataref`,
		}, {
			// An empty outcome is a decision the seat made and did not write
			// down. Saying so is what makes it a decision rather than a role
			// that stopped working.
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

// Every one of those refusals is the last thing a seat can do wrong, and none
// of them is the whole of it: a seat may emit its own events, say its own
// words, set its own timers, coordinate with a neighbour and ask an aircraft
// to read a dataref.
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

// Text stays English because the readback check, the callsign check and every
// exchange handed to a model read it. Spoken is what the cockpit says. A seat
// with no words in the pilot's language leaves Spoken empty rather than
// half-translating, and then Text is what is said.
func TestWhatIsSaidFallsBackToTheEnglishItWasWrittenIn(t *testing.T) {
	translated := &contract.Transmission{Text: "Climb and maintain flight level three eight zero.", Spoken: "Montez et maintenez le niveau de vol trois-huit-zéro."}
	assert.Equal(t, "Montez et maintenez le niveau de vol trois-huit-zéro.", translated.Said())

	nothing := &contract.Transmission{Text: "Climb and maintain flight level three eight zero."}
	assert.Equal(t, "Climb and maintain flight level three eight zero.", nothing.Said(),
		"a pilot with no French book hears English, not nothing")

	// Language is only the language of Spoken, so with no Spoken there is no
	// language to say, whatever the transmission was marked with.
	english := &contract.Transmission{Text: "Roger.", Language: contract.LanguageFrench}
	assert.Equal(t, contract.LanguageEnglish, english.SaidIn())

	french := &contract.Transmission{Text: "Roger.", Spoken: "Reçu.", Language: contract.LanguageFrench}
	assert.Equal(t, contract.LanguageFrench, french.SaidIn())
}
