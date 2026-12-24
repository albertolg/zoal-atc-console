package aipilot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) count(text string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.buf.String(), text)
}

const (
	stallWarning = "ai pilot has had nothing to do"
	stallAfter   = 200 * time.Millisecond
)

// stalledOnGround boards an aircraft whose Ground menu offers a call and
// expects none, as ACA465's did after its push (#1218), with the aircraft
// moving at groundspeed kts.
func stalledOnGround(t *testing.T, groundspeed float64, items ...panel.PilotMenuItem) *lockedLog {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	_, own, streams := openConsole(t)

	log := &lockedLog{}
	pilots, cockpit, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: "console-a",
		Sleep: func(context.Context, time.Duration) error { return nil }},
		aipilot.PilotsConfig{Every: 20 * time.Millisecond, StallAfter: stallAfter}, slog.New(slog.NewTextHandler(log, nil)))
	require.NoError(t, err)
	go func() { _ = pilots.Run(ctx) }()
	at := func(time.Time) wire.TelemetrySnapshot {
		return wire.TelemetrySnapshot{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true,
			GroundspeedKts: groundspeed, COM1FreqMHz: 121.9}
	}
	require.NoError(t, cockpit.Board(ctx, aircraft, at))
	t.Cleanup(func() { _ = cockpit.Leave(context.Background(), aircraft.FlightID, "test") })

	if len(items) == 0 {
		items = []panel.PilotMenuItem{
			{Key: "taxi_departure", Label: "Request taxi", Sentence: "request taxi"},
			{Key: "radio_check", Label: "Radio check", Sentence: "radio check"},
		}
	}
	body, err := json.Marshal(panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Station: "CYOW_GND", Revision: 4,
		Items: items})
	require.NoError(t, err)
	menu, err := gateway.NewEgressEnvelope("menu-4", time.Now(), aircraft.FlightID, 0, wire.NewGUIEvent(panel.MenuEvent, body))
	require.NoError(t, err)
	_, err = streams.Publish(ctx, gateway.EgressStream(aircraft.FlightID), menu)
	require.NoError(t, err)
	return log
}

func TestAPilotStoppedWithNothingExpectedSaysSoOnce(t *testing.T) {
	log := stalledOnGround(t, 0)
	require.Eventually(t, func() bool { return log.count(stallWarning) > 0 }, 3*time.Second, 20*time.Millisecond)
	time.Sleep(10 * stallAfter)
	assert.Equal(t, 1, log.count(stallWarning), "once, not every tick")
	assert.Equal(t, 1, log.count("stall=no_expected_call"))
	assert.Equal(t, 1, log.count("station=CYOW_GND"))
}

func TestAPilotTaxiingIsNotStalled(t *testing.T) {
	log := stalledOnGround(t, 15)
	time.Sleep(10 * stallAfter)
	assert.Zero(t, log.count(stallWarning), "moving is something to do")
}

// A call Ground never answers is made again a few times, then the pilot waits
// and reports it, rather than sitting at the gate for good in silence.
func TestAPilotNobodyAnswersCallsAgainAFewTimes(t *testing.T) {
	bound(t, &aipilot.DwellMin, &aipilot.DwellMax, 0, time.Millisecond)
	bound(t, &aipilot.RepeatMin, &aipilot.RepeatMax, 50*time.Millisecond, 100*time.Millisecond)

	log := stalledOnGround(t, 0,
		panel.PilotMenuItem{Key: "taxi_departure", Label: "Request taxi", Sentence: "request taxi", Expected: true},
		panel.PilotMenuItem{Key: "radio_check", Label: "Radio check", Sentence: "radio check"})
	pressed := "ai pilot pressed"
	require.Eventually(t, func() bool { return log.count(pressed) == 1+aipilot.MaxRepeats }, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, aipilot.MaxRepeats, log.count("ai pilot calls again"))
	require.Eventually(t, func() bool { return log.count("stall=no_answer") == 1 }, 3*time.Second, 20*time.Millisecond)
	time.Sleep(5 * aipilot.RepeatMax)
	assert.Equal(t, 1+aipilot.MaxRepeats, log.count(pressed), "and then it waits")
}
