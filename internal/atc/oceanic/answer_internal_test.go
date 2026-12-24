package oceanic

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The sheet is what this position can report, right now. A key offered with
// nothing behind it invites a question that cannot be answered, so it is left
// off rather than offered empty.
func TestTheSheetCarriesOnlyWhatThisPositionHolds(t *testing.T) {
	m := &Module{}
	assert.Empty(t, m.sheet(State{}), "an aircraft that has said nothing is one there is nothing to ask about")

	assert.Equal(t, "37000", detail(t, m.sheet(State{Assigned: &Level{AltitudeFt: 37000}}), factAssignedLevel))
	assert.Equal(t, "35000", detail(t, m.sheet(State{ReportedAltitudeFt: 35000}), factReportedLevel))
	assert.Equal(t, "DOGAL", detail(t, m.sheet(State{NextFix: "DOGAL"}), factNextFix))
	assert.Equal(t, "2", detail(t, m.sheet(State{Reports: 2}), factReportsReceived))

	assert.NotContains(t, keysOf(m.sheet(State{Assigned: &Level{ID: "tx-1"}})), factAssignedLevel,
		"a level with no altitude in it is nothing to report")
	assert.NotContains(t, keysOf(m.sheet(State{NextFix: "   "})), factNextFix)
}

func detail(t *testing.T, facts []answer.Fact, key string) string {
	t.Helper()
	for _, fact := range facts {
		if fact.Key == key {
			return fact.Detail
		}
	}
	return ""
}

func keysOf(facts []answer.Fact) []string {
	var keys []string
	for _, fact := range facts {
		keys = append(keys, fact.Key)
	}
	return keys
}

// Every value is looked up again here rather than taken from the answer: what
// the model chose is a key, and only this position says what is behind it.
func TestEachFactIsSaidTheWayThisPositionSaysIt(t *testing.T) {
	m := &Module{}
	input := contract.Input{Station: contract.StationView{Country: "USA"}}
	state := State{Assigned: &Level{AltitudeFt: 37000}, ReportedAltitudeFt: 35000,
		NextFix: "DOGAL", Reports: 2}

	assert.Equal(t, "maintain flight level three seven zero", m.phrase(state, input, factAssignedLevel).In(contract.LanguageEnglish))
	assert.Equal(t, "you reported flight level three five zero", m.phrase(state, input, factReportedLevel).In(contract.LanguageEnglish))
	assert.Equal(t, "your next reporting point is DOGAL", m.phrase(state, input, factNextFix).In(contract.LanguageEnglish))
	assert.Equal(t, "I have 2 position reports from you", m.phrase(state, input, factReportsReceived).In(contract.LanguageEnglish))
}

// A fact asked for that this position no longer holds is said by nothing, and
// a key it never had at all is a bug in the sheet rather than in the answer.
// Neither reaches a radio.
func TestAFactThatIsNotHeldSaysNothing(t *testing.T) {
	m := &Module{}
	input := contract.Input{Station: contract.StationView{Country: "USA"}}

	for _, one := range []struct {
		name  string
		state State
		key   string
	}{
		{"no level was ever issued", State{}, factAssignedLevel},
		{"a level with no altitude", State{Assigned: &Level{ID: "tx-1"}}, factAssignedLevel},
		{"no level was reported", State{}, factReportedLevel},
		{"no next fix", State{}, factNextFix},
		{"no reports", State{}, factReportsReceived},
		{"a key this position never offered", State{Reports: 1}, "a_fact_this_seat_never_had"},
	} {
		t.Run(one.name, func(t *testing.T) {
			assert.Nil(t, m.phrase(one.state, input, one.key))
		})
	}
}

// Several facts asked for at once are one transmission, said one after another.
func TestSeveralFactsAreOneTransmission(t *testing.T) {
	m := &Module{}
	input := contract.Input{Station: contract.StationView{Country: "USA"}}
	state := State{ReportedAltitudeFt: 35000, NextFix: "DOGAL", Reports: 2}

	assert.Equal(t, "you reported flight level three five zero, your next reporting point is DOGAL, "+
		"I have 2 position reports from you.",
		m.reportFacts(state, input, []string{factReportedLevel, factNextFix, factReportsReceived}).In(contract.LanguageEnglish))

	assert.Nil(t, m.reportFacts(state, input, nil), "nothing asked for is nothing said")
	assert.Nil(t, m.reportFacts(State{}, input, []string{factAssignedLevel}),
		"a key with nothing behind it makes no transmission at all")
}
