package aipilot_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// Two seats offer a menu on one channel: a terminal still holding the
// aircraft, and the centre it has flown into, which expects it to check in.
// Each publishes again on every position report. Kept as one menu per channel
// they replaced each other, the pilot's clock restarted on every swap, and
// ROU2003 never checked in with Winnipeg in five hours.
func TestTwoSeatsOnOneChannelDoNotStopTheCall(t *testing.T) {
	ctx := t.Context()
	pilots, streams := quietPilot(t, nil)
	aipilot.DwellMin, aipilot.DwellMax = 300*time.Millisecond, 301*time.Millisecond
	arrival := panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleApproach, Station: "CYYZ_APP", Revision: 14,
		Items: []panel.PilotMenuItem{{Key: "field_in_sight", Label: "Field in sight", Sentence: "field in sight"}}}
	centre := panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleCenter, Station: "CZWG_CTR", Revision: 1,
		Items: []panel.PilotMenuItem{{Key: "check_in", Label: "Check in", Sentence: "WINNIPEG, 3100 feet", Expected: true}}}
	go func() { _ = pilots.Run(ctx) }()

	var keys []string
	require.Eventually(t, func() bool {
		pilots.Menu(aircraft.FlightID, centre)
		pilots.Menu(aircraft.FlightID, arrival)
		keys = append(keys, pressed(t, ctx, streams)...)
		return slices.Contains(keys, "check_in")
	}, 5*time.Second, 50*time.Millisecond, "the call the centre expects is made")
}

// A pilot saved before seats were kept resumes with the menu it had.
func TestAPilotSavedWithOneMenuPerChannelResumes(t *testing.T) {
	pilots, _, err := aipilot.NewPilots(struct{ gateway.Ownership }{}, struct{ event.Stream }{},
		aipilot.CockpitConfig{Consumer: "console-a"}, aipilot.PilotsConfig{}, nil)
	require.NoError(t, err)
	menu := panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Station: "CYOW_GND", Revision: 2,
		Items: []panel.PilotMenuItem{{Key: "taxi_in", Label: "Taxi", Sentence: "request taxi", Expected: true}}}
	at := time.Date(2026, 12, 1, 19, 4, 0, 0, time.UTC)
	pilots.Resume("ai:tt:1:20261201", aipilot.MindSnapshot{
		Menus:   map[contract.FrequencyHz]panel.PilotMenu{121900000: menu},
		ShownAt: map[contract.FrequencyHz]time.Time{121900000: at}})
	snap, ok := pilots.Snapshot("ai:tt:1:20261201")
	require.True(t, ok)
	require.Equal(t, menu, snap.Menus[121900000])
	require.Equal(t, at, snap.Seats[121900000]["CYOW_GND"].ShownAt)
}
