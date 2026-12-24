package delivery

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// What this position takes as the pilot saying their own callsign, given what
// the model read as the callsign and the whole transmission. Ground is asked
// the same transmissions in a test of its own.
func TestWhatCountsAsThePilotsOwnCallsign(t *testing.T) {
	table := scenario.CallsignOperators()
	for _, tc := range scenario.ClaimedCallsigns() {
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
