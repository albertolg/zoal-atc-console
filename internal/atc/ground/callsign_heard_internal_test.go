package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// What this position takes as the pilot saying their own callsign, given what
// the model read as the callsign and the whole transmission. Delivery is asked
// the same transmissions in a test of its own.
func TestWhatCountsAsThePilotsOwnCallsign(t *testing.T) {
	table := scenario.CallsignOperators()
	table["ZTZ"] = [2]string{"TOWER", ""}
	for _, tc := range append(scenario.ClaimedCallsigns(), []scenario.ClaimedCallsign{
		{
			Name: "another operator's company", Callsign: "DAL114", Claimed: "United Airlines one fourteen",
			Said: "United Airlines one fourteen, request", Theirs: false,
		},
		{
			Name: "another operator of two words", Callsign: "DAL114", Claimed: "Air China 114",
			Said: "Air China 114, request", Theirs: false,
		},
		{
			Name: "another operator of two words run together", Callsign: "DAL114", Claimed: "airchina114",
			Said: "airchina114, request", Theirs: false,
		},
		{
			// With no other 114 in the picture, a word that is nobody's name
			// and spells no letters is the transcriber's (garbledLetters).
			Name: "garbled, and nobody's name", Callsign: "DAL114", Claimed: "Dultah 114",
			Said: "Dultah 114, request", Theirs: true,
		},
		{
			Name: "garbled letters, as into Van Nuys", Callsign: "FB14", Claimed: "FOXTRABRO 14",
			Said: "FOXTRABRO 14, request", Theirs: true,
		},
		{
			// TOWER is ZTZ's telephony, but in front of a callsign it is the
			// station the pilot called.
			Name: "a facility another operator is named for", Callsign: "FB14", Claimed: "Tower, 14",
			Said: "Tower, 14, request", Theirs: true,
		},
		{
			Name: "garbled words, as into Van Nuys", Callsign: "FB14", Claimed: "Puck Trout, Bravo 14",
			Said: "Puck Trout, Bravo 14, request", Theirs: true,
		},
	}...) {
		t.Run(tc.Name, func(t *testing.T) {
			input := contract.Input{
				Flight:     contract.FlightView{Callsign: tc.Callsign},
				Transcript: &contract.Transcript{Text: tc.Said},
			}
			theirs, _ := spokenIdentityMatches(table, input, judgement{Slots: contract.Slots{"callsign": tc.Claimed}})
			assert.Equal(t, tc.Theirs, theirs)
		})
	}
}
