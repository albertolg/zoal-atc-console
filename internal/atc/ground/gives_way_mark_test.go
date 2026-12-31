package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// flyUntold flies two for some seconds with no word from Ground.
func flyUntold(seconds int, a, b *bound) {
	for range seconds {
		first, second := a.flight.Neighbour(), b.flight.Neighbour()
		first.FlightID, second.FlightID = a.callsign, b.callsign
		a.flight.Traffic([]motion.Neighbour{second})
		b.flight.Traffic([]motion.Neighbour{first})
		a.flight.Advance(1)
		b.flight.Advance(1)
	}
}

// At a simulated Denver SWA1838 was told to give way to FFT2907 where Hotel meets Alpha Alpha.
// FFT2907 was through half a minute later. SWA4428 was then told to give way to SWA1838 at the
// same place. Neither heard a "hold position" in time, both stopped 54 metres short, and 33
// aircraft stood there two and a half hours later.
func TestNobodyIsToldToGiveWayToOneThatGivesWayThere(t *testing.T) {
	first := &bound{callsign: "SWA1838", at: geo.At(39.852312, -104.666910), heading: 270}
	second := &bound{callsign: "SWA4428", at: geo.At(39.852749, -104.670352), heading: 270}
	zones := newAuthority()
	for _, zone := range contract.ZonesAlong("KDEN", "FFT2907", "taxi", scenarioNow.Add(time.Hour), []string{"n591", "n293", "n135", "n136"}) {
		zones.give(zone)
	}
	first.rolls(0)
	second.rolls(0)
	frontier := stopped("FFT2907", 39.852840, -104.682050, scenarioNow)
	frontier.Identification = contract.IdentificationReported
	first.sendBound(t, "34L", zones, func(time.Time) []contract.Track { return []contract.Track{frontier} }, second)
	require.NoError(t, zones.Release(t.Context(), "KDEN", "FFT2907"))
	given := groundState(t, first.h).Taxi.Taxi.GiveWayAt
	require.NotNil(t, given)
	junction := geo.At(39.852292, -104.682363)
	require.Less(t, junction.SurfaceMeters(*given), 5.0)

	taxi := second.sendBound(t, "34L", zones, nobody, first)
	assert.Nil(t, taxi.Taxi.GiveWayAt)
	assert.NotContains(t, taxi.Phrase.Text, "give way")

	flyUntold(400, first, second)
	for _, b := range []*bound{first, second} {
		assert.Greater(t, junction.SurfaceMeters(b.flight.State.Position), 300.0, "%s is through", b.callsign)
	}
}

// The mark goes with the taxi it belongs to: a new one that gives way nowhere takes it away.
func TestTheMarkOfAGiveWayGoesWithItsTaxi(t *testing.T) {
	zones, inUse := newAuthority(), "34L"
	for _, zone := range contract.ZonesAlong("KDEN", "FFT2907", "taxi", scenarioNow.Add(time.Hour), []string{"n591", "n293", "n135", "n136"}) {
		zones.give(zone)
	}
	marks := func() (marks int) {
		held, err := zones.Held(t.Context(), "KDEN", "SWA1838")
		require.NoError(t, err)
		for _, zone := range held {
			if zone.Place == "gives way intersection:n135" {
				require.NoError(t, zone.Validate())
				marks++
			}
		}
		return marks
	}
	frontier := stopped("FFT2907", 39.852840, -104.682050, scenarioNow)
	frontier.Identification = contract.IdentificationReported
	h := denverFor(t, "SWA1838", "runway 34L", &inUse, zones)
	issuedTaxi(t, h, standing(39.852312, -104.666910, 270, frontier))
	assert.Equal(t, 1, marks())

	require.NoError(t, zones.Release(t.Context(), "KDEN", "FFT2907"))
	issuedTaxi(t, h, standing(39.852312, -104.666910, 270))
	assert.Zero(t, marks())
}
