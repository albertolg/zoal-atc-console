package flight_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// renamed is a dataset in which Palm Beach is the cycle's KDJT, and which
// cannot answer about one field at all.
type renamed struct{}

func (*renamed) CurrentAirport(_ context.Context, ident string) (string, error) {
	switch ident {
	case "KPBI":
		return "KDJT", nil
	case "BROKEN":
		return "", errors.New("dataset unreadable")
	}
	return ident, nil
}

// The simulator names the field from its own scenery, which still calls Palm
// Beach KPBI; the record holds the console's KDJT, so a controller at KDJT
// comparing the two sees one field (#1302). A dataset that cannot answer
// costs the rename, never the report.
func TestTheRecordHoldsTheConsolesIdentifierForTheSimulatorsAirport(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)
	projected := redisstore.NewFlightStore(client, 0)
	projector, err := flight.NewProjector(projected, streams,
		flight.ProjectorConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond, Airports: &renamed{}},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	go func() { _ = projector.Run(t.Context()) }()

	for flightID, airport := range map[string]string{"palm": "KPBI", "ottawa": "CYOW", "lost": "BROKEN"} {
		publish(t, streams, gateway.TelemetryStream, "tel-"+flightID, event.TypePluginTelemetry, gateway.TelemetryReport{
			FlightID: flightID, ObservedAt: time.Now().UTC(),
			State: &wire.TelemetrySnapshot{LatitudeDeg: 26.68, LongitudeDeg: -80.09, COM1FreqMHz: 119.1,
				OnGround: true, AirportID: airport},
		})
	}
	for flightID, want := range map[string]string{"palm": "KDJT", "ottawa": "CYOW", "lost": "BROKEN"} {
		require.Eventually(t, func() bool {
			record, found, err := projected.Load(t.Context(), flightID)
			return err == nil && found && record.AirportID == want
		}, 5*time.Second, 20*time.Millisecond, flightID)
	}
}
