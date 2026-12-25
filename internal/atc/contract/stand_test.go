package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Every flight asking for a stand has to contend on the same key, so the key
// must identify the stand however it was written.
func TestOneStandIsOneStandWhoeverHoldsIt(t *testing.T) {
	// A stand is known by its name, which is stable across dataset rebuilds.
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

	// The same name at another field, or another name here, is another stand.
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
			// Two fields may publish the same stand name.
			name:   "no stand",
			break_: func(hold *contract.StandHold) { hold.Stand = "\t" },
			want:   "atc contract: stand hold needs a stand",
		}, {
			// Only the flight holding a stand may release it, so a hold has to
			// name one.
			name:   "no flight",
			break_: func(hold *contract.StandHold) { hold.FlightID = "  " },
			want:   "atc contract: stand hold needs a flight",
		}, {
			// A hold with no expiry could never be given back if the console
			// that took it died.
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
