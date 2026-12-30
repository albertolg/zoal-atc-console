package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func orderWith(flightID string, until time.Time) *landingOrder {
	return &landingOrder{places: []contract.LandingPlace{{FlightID: flightID, Runway: "35R", StationID: "KDEN_APP", Cleared: true, Until: until}}}
}

// UAL1770 was on vectors at a simulated Denver, level at 10,000 feet and head-on with
// SWA1755 at the same level, which had just been cleared for its approach. SWA1755 was
// not turned because it was cleared, and UAL1770 because SWA1755 was the one to turn.
// They passed 1.1 miles apart.
func TestAnArrivalIsTurnedForOneClearedForItsApproach(t *testing.T) {
	flown := func(order *landingOrder) (string, *turnsNoted) {
		a := denver35R(39.514699, -104.618804, 10000, 162.3, 180)
		a.told(Assignment{AltitudeFt: 10000, HeadingDeg: 155, HeadingTrueDeg: 162.3})
		a.state.Vectoring = &Vectoring{Runway: "35R", Ident: "I35R", AltitudeFt: 9000}
		if _, drawn := a.m.boundFor(t.Context(), a.state, a.input); !drawn {
			field, _ := a.m.field(t.Context(), a.input)
			a.state.Vectoring.Ident = field.Approaches("35R")[0].Ident
		}
		a.flying("the other", 39.377242, -104.570781, 10000, 170, 332.3, 10000)
		if order != nil {
			a.m.landing = order
		}
		said, _ := a.report(t)
		noted, _ := a.noted(t)
		if said == nil {
			return "", noted
		}
		return said.Text, noted
	}
	now := denver35R(39.5, -104.6, 10000, 0, 180).input.Since()

	_, noted := flown(nil)
	require.NotNil(t, noted)
	assert.Equal(t, notTurnedTheirs, noted.Pairs[0].Reason, "neither is cleared, and the other turns")
	_, noted = flown(orderWith("the other", now.Add(-time.Second)))
	require.NotNil(t, noted)
	assert.Equal(t, notTurnedTheirs, noted.Pairs[0].Reason, "a line that has lapsed")

	text, _ := flown(orderWith("the other", now.Add(clearedStands)))
	assert.Contains(t, text, "traffic, ")
	assert.Contains(t, text, "turn ")
}
