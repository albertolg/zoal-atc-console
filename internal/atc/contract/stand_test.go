package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Two pilots landing a minute apart and asking for a gate would both be sent to
// the same one if the answer came from surveillance alone, because an aircraft
// taxiing to it is not on it until it arrives. The hold is taken from the
// moment Ground names it, so its identity is what has to be exact.
func TestOneStandIsOneStandWhoeverHoldsIt(t *testing.T) {
	// The same stand, however it was written: the dataset is rebuilt nightly and
	// a stand's name is the one fact about it that survives.
	for _, test := range []struct {
		name     string
		facility string
		stand    string
	}{
		{"as published", "CYYZ", "A12"},
		{"lower case", "cyyz", "a12"},
		{"padded with spaces", " CYYZ ", " A12 "},
	} {
		t.Run(test.name, func(t *testing.T) {
			hold := &contract.StandHold{Facility: test.facility, Stand: test.stand}
			assert.Equal(t, "CYYZ:A12", hold.Key())
		})
	}

	// A stand at another field is another stand, and a stand that is not this
	// one is another stand.
	here := &contract.StandHold{Facility: "CYYZ", Stand: "A12"}
	assert.NotEqual(t, here.Key(), (&contract.StandHold{Facility: "CYUL", Stand: "A12"}).Key())
	assert.NotEqual(t, here.Key(), (&contract.StandHold{Facility: "CYYZ", Stand: "A13"}).Key())
}

func TestAHoldIsRefusedUnlessSomethingCouldGiveItBack(t *testing.T) {
	until := time.Date(2026, 12, 21, 18, 5, 0, 0, time.UTC)

	whole := func() *contract.StandHold {
		hold := &contract.StandHold{
			Facility: "CYYZ",
			Stand:    "A12",
			FlightID: " cyyz-ac21 ",
			Until:    until,
		}
		return hold
	}

	assert.NoError(t, whole().Validate())

	for _, test := range []struct {
		name   string
		break_ func(hold *contract.StandHold)
		want   string
	}{
		{
			name:   "no field",
			break_: func(hold *contract.StandHold) { hold.Facility = "  " },
			want:   "atc contract: stand hold needs a facility",
		}, {
			// Two fields publish a stand named W5. Without the field the key is
			// ":W5" and both of them are the same stand.
			name:   "no stand",
			break_: func(hold *contract.StandHold) { hold.Stand = "\t" },
			want:   "atc contract: stand hold needs a stand",
		}, {
			// A hold nobody holds is a gate nobody can be given, and it is the
			// first aircraft that asks who is stopped for it.
			name:   "no flight",
			break_: func(hold *contract.StandHold) { hold.FlightID = "  " },
			want:   "atc contract: stand hold needs a flight",
		}, {
			// A hold with no expiry is a gate nothing can give back once the
			// console that took it dies.
			name:   "no expiry",
			break_: func(hold *contract.StandHold) { hold.Until = time.Time{} },
			want:   "atc contract: stand hold needs an expiry",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			hold := whole()
			test.break_(hold)
			assert.EqualError(t, hold.Validate(), test.want)
		})
	}
}
