package terrain_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// flatGrid is a console with no scenery: one minimum everywhere.
type flatGrid int

func (g flatGrid) OffRouteMinimum(context.Context, int, int) (int, bool, error) {
	return int(g), true, nil
}

type telemetryTail []event.Delivery

func (t telemetryTail) Tail(context.Context, string, int64) ([]event.Delivery, error) { return t, nil }

type assignedLevels map[string]int

func (a assignedLevels) Assigned(_ context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	feet, found := a[flightID]
	return contract.LevelAssignment{FlightID: flightID, AltitudeFt: feet}, found, nil
}

func reportOf(t *testing.T, flightID string, at geo.Point, altitudeFt, heightFt float64) event.Delivery {
	t.Helper()
	envelope, err := event.New(flightID+":1", event.TypePluginTelemetry, time.Unix(1_800_000_000, 0), gateway.TelemetryReport{
		FlightID: flightID,
		State: &wire.TelemetrySnapshot{
			LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: altitudeFt, HeightAGLFt: heightFt,
		},
	})
	require.NoError(t, err)
	return event.Delivery{EntryID: "1-1", Event: envelope}
}

func TestTheWatchWritesDownALevelBelowTheMinimumOnce(t *testing.T) {
	var written bytes.Buffer
	log := slog.New(slog.NewTextHandler(&written, nil))
	ground, err := terrain.New(flatGrid(5000), terrain.GroundConfig{}, log)
	require.NoError(t, err)
	levels := assignedLevels{"low": 4000, "high": 9000}
	watch, err := terrain.NewWatch(ground, levels, telemetryTail{
		reportOf(t, "low", geo.At(-45, 168.5), 12_000, 9000),
		reportOf(t, "high", geo.At(-45, 168.5), 12_000, 9000),
		reportOf(t, "unassigned", geo.At(-45, 168.5), 12_000, 9000),
	}, terrain.WatchConfig{}, log)
	require.NoError(t, err)

	const line = "assigned level is below the terrain minimum"
	require.NoError(t, watch.Look(context.Background()))
	require.NoError(t, watch.Look(context.Background()))
	assert.Equal(t, 1, strings.Count(written.String(), line), written.String())
	assert.Contains(t, written.String(), "flight_id=low")

	levels["low"] = 4500
	require.NoError(t, watch.Look(context.Background()))
	assert.Equal(t, 2, strings.Count(written.String(), line), "a new level is a new line")
}

func TestAWatchNeedsItsPorts(t *testing.T) {
	_, err := terrain.NewWatch(nil, assignedLevels{}, telemetryTail{}, terrain.WatchConfig{}, nil)
	require.Error(t, err)
}
