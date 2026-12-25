package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Only an IFR strip with a destination authorizes a route and a level.
func TestOnlyAnIFRClearanceToSomewhereIsAClearance(t *testing.T) {
	for _, test := range []struct {
		name  string
		strip contract.Strip
		want  bool
	}{
		{
			name: "an IFR flight to a published field",
			strip: contract.Strip{
				IFR: true, DestinationICAO: "CYYZ", Destination: "Toronto Pearson",
				Route: "BEDEY4 BEDEY DCT WYNDE", AltitudeFt: 11_000, SquawkCode: "2341",
			},
			want: true,
		}, {
			// A VFR departure carries a code and a channel and no clearance
			// limit.
			name: "a VFR flight has a code and a channel and no clearance",
			strip: contract.Strip{
				IFR: false, VFR: "departing", DepartureFrequencyHz: 121_100_000,
			},
			want: false,
		}, {
			// IFR alone is not enough without a destination.
			name:  "an IFR flight with nowhere to go",
			strip: contract.Strip{IFR: true, Route: "BEDEY4 BEDEY"},
			want:  false,
		}, {
			name:  "a destination that is only whitespace",
			strip: contract.Strip{IFR: true, DestinationICAO: "   "},
			want:  false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			strip := test.strip
			assert.Equal(t, test.want, strip.Cleared())
		})
	}
}

// A clearance out of one field is not authority at another, and a strip with no
// field on it is not authority anywhere. Case and padding do not matter.
func TestAClearanceOnlyMeansAnythingAtTheFieldThatIssuedIt(t *testing.T) {
	strip := &contract.Strip{FlightID: "f-1", Facility: "  CYYZ  "}

	assert.True(t, strip.IssuedFrom("cyyz"), "case does not make it another field")
	assert.True(t, strip.IssuedFrom("  CYYZ "), "nor does how it was typed")
	assert.False(t, strip.IssuedFrom("CYUL"))
	assert.False(t, strip.IssuedFrom(""), "a field nobody named is not a field")
	assert.False(t, strip.IssuedFrom("   "))
}

// A strip needs a flight, the field it came from, the clearance it records so a
// withdrawal can name it, and a time so that it cannot replace a newer one.
func TestAClearanceIsRefusedUnlessEveryPositionCouldReadIt(t *testing.T) {
	issued := time.Date(2026, 12, 21, 17, 53, 0, 0, time.UTC)

	whole := func() *contract.Strip {
		strip := &contract.Strip{
			FlightID:    "f-1",
			Facility:    "CYYZ",
			ClearanceID: "clr-1",
			IssuedAt:    issued,
			IssuedBy:    "delivery",
			IFR:         true,
			Destination: "Toronto Pearson",
		}
		return strip
	}

	assert.NoError(t, whole().Validate())

	for _, test := range []struct {
		name   string
		break_ func(strip *contract.Strip)
		want   string
	}{
		{
			name:   "no flight",
			break_: func(strip *contract.Strip) { strip.FlightID = "  " },
			want:   "atc contract: strip needs a flight",
		}, {
			name:   "no field",
			break_: func(strip *contract.Strip) { strip.Facility = "" },
			want:   "atc contract: strip needs the facility it was issued at",
		}, {
			name:   "no clearance it records",
			break_: func(strip *contract.Strip) { strip.ClearanceID = "" },
			want:   "atc contract: strip needs the clearance it records",
		}, {
			name:   "no time it was issued",
			break_: func(strip *contract.Strip) { strip.IssuedAt = time.Time{} },
			want:   "atc contract: strip needs the time it was issued",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			strip := whole()
			test.break_(strip)
			assert.EqualError(t, strip.Validate(), test.want)
		})
	}
}
