package dashboard_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
)

// A pilot is filed into every area within reach, and an area they have left
// keeps a frozen copy of them until its picture expires. After a reconnect the
// map drew the copy from whichever picture sorted first — the pilot where
// they had been — and never the report they had just made.
func TestTheMapDrawsAReconnectedPilotWhereTheyAreNow(t *testing.T) {
	now := time.Now().UTC()
	pilots := flights{"flight-a": {ID: "flight-a", Callsign: "QTR816", Connected: true}}
	copyAt := func(lat, lon float64, seen time.Time) surveillance.Track {
		return surveillance.Track{ID: "participant:flight-a", FlightID: "flight-a",
			Callsign: "QTR816", Class: contract.TrackParticipant, LatitudeDeg: lat, LongitudeDeg: lon,
			Connected: true, LastSeen: seen}
	}
	radar := fakePictures{pictures: []surveillance.Picture{
		{FacilityID: "N22E062", Tracks: []surveillance.Track{copyAt(23.0, 63.0, now.Add(-90*time.Second))}},
		{FacilityID: "N24E064", Tracks: []surveillance.Track{copyAt(24.45, 64.17, now.Add(-time.Second))}},
		// A pilot who dropped and has been silent past the freshness window,
		// on a picture nobody has rebuilt since.
		{FacilityID: "N50E010", Tracks: []surveillance.Track{{ID: "participant:flight-b",
			FlightID: "flight-b", Class: contract.TrackParticipant, LatitudeDeg: 50.1, LongitudeDeg: 10.1,
			Connected: true, LastSeen: now.Add(-40 * time.Second)}}},
	}}
	dash, err := dashboard.New(&fakeFlow{}, &radar, dashboard.Config{Tails: tails{}, Flights: pilots})
	require.NoError(t, err)
	view, err := dash.Positions(t.Context())
	require.NoError(t, err)

	require.Len(t, view.Aircraft, 2)
	byID := map[string]dashboard.TrafficView{}
	for _, a := range view.Aircraft {
		byID[a.ID] = a
	}
	reconnected := byID["participant:flight-a"]
	assert.InDelta(t, 24.45, reconnected.Latitude, 1e-9, "the newest report, not the first picture's copy")
	assert.True(t, reconnected.Connected)
	dropped := byID["participant:flight-b"]
	assert.False(t, dropped.Connected, "silent past freshness, whatever the frozen picture says")
	assert.Equal(t, contract.TrackStaleParticipant, dropped.Class)
}
