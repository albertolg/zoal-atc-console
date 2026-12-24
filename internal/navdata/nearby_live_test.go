//go:build xplane

// The field offered to an aircraft in an emergency, against the simulator's
// own files (#1387).
package navdata_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func TestTheNearestFieldOfferedIsOneThatCanTakeTheAircraft(t *testing.T) {
	store := newMemoryStore()
	build(t, liveInstallation(t), store, "nearby-live")
	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)
	fields := contract.LandingFields{
		Airports: navdata.ControllerAirports(dataset), Nearby: navdata.ControllerNearby(dataset), Surfaces: dataset,
		Wake: aircraft.Doc8643(), Sizes: aircraft.FAACharacteristics(),
	}
	for _, at := range []struct {
		name, aircraftType, want string
		latitude, longitude      float64
	}{
		{"DAL1561 over Pueblo", "B752", "KPUB", 38.0699, -104.3278},
		{"out of La Guardia", "A320", "", 40.86, -73.88},
		{"a Cessna near Ottawa", "C172", "", 45.40, -75.90},
		{"a heavy over Nebraska", "B77W", "", 41.4, -99.6},
	} {
		state := contract.AircraftState{LatitudeDeg: at.latitude, LongitudeDeg: at.longitude, AircraftType: at.aircraftType}
		started := time.Now()
		field, found := fields.Nearest(context.Background(), state)
		require.True(t, found, at.name)
		statePosition := state.Position()
		t.Logf("%s: %s %s, %.0f NM, in %s", at.name, field.ICAO, field.Name,
			statePosition.DistanceNM(geo.At(field.LatitudeDeg, field.LongitudeDeg)), time.Since(started))
		if at.want != "" {
			assert.Equal(t, at.want, field.ICAO, at.name)
		}
	}
	pueblo := contract.AircraftState{LatitudeDeg: 38.0699, LongitudeDeg: -104.3278, AircraftType: "B752"}
	assert.Equal(t, "KPUB", fields.Named(context.Background(), "Pueblo", pueblo))
}
