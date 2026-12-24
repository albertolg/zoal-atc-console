package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A strip is the clearance an aircraft is actually flying under, and the first
// question every position after the one that issued it asks is whether this is
// a clearance at all: an IFR flight to somewhere, which is the only kind that
// authorizes a route and a level.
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
			// limit, so a position reading this has no route or level to enforce.
			name: "a VFR flight has a code and a channel and no clearance",
			strip: contract.Strip{
				IFR: false, VFR: "departing", DepartureFrequencyHz: 121_100_000,
			},
			want: false,
		}, {
			// An IFR flight with no destination was not cleared anywhere, even
			// though the rules it was issued under were IFR.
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

// A clearance out of one field is not authority at another, so a position
// reads the facility off the strip before it reads anything else on it. The
// comparison is the way a callsign is said, and a strip with no field on it is
// not authority anywhere.
func TestAClearanceOnlyMeansAnythingAtTheFieldThatIssuedIt(t *testing.T) {
	strip := &contract.Strip{FlightID: "f-1", Facility: "  CYYZ  "}

	assert.True(t, strip.IssuedFrom("cyyz"), "case does not make it another field")
	assert.True(t, strip.IssuedFrom("  CYYZ "), "nor does how it was typed")
	assert.False(t, strip.IssuedFrom("CYUL"))
	assert.False(t, strip.IssuedFrom(""), "a field nobody named is not a field")
	assert.False(t, strip.IssuedFrom("   "))
}

// A strip with a hole in it cannot be read as authority: no flight to attach
// it to, no field it came out of, no clearance it records so a withdrawal could
// name it, and no time on it so it would replace anything.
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
