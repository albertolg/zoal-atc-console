package approach

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// sectored is an arrival for 35R at Denver as the console has it: the highest sector the field
// publishes is 10,900 feet, and an arrival is brought no lower on its way in. Kden/13 (31
// December 2026) flew with the rule of A182 and gave 10,900 thirty-five times.
func sectored(latitude, longitude, altitudeFt, track, knots float64) *flownOn {
	a := denver35R(latitude, longitude, altitudeFt, track, knots)
	published := a.m.airports
	a.m.airports = contract.AirportsFunc(func(ctx context.Context, id string) (contract.Airport, bool, error) {
		airport, found, err := published.Airport(ctx, id)
		airport.SafeAltitudes = []contract.SafeAltitude{{CentreLatitudeDeg: 39.8617, CentreLongitudeDeg: -104.6732,
			Sectors: []contract.SafeSector{{FromBearingDeg: 180, RadiusNM: 25, AltitudeFt: 10900}}}}
		return airport, found, err
	})
	a.m.levels = recordedLevels{}
	return a
}

// SWA668 called in level at 13,000 with FFT2350 seven miles away, and was brought down to 10,900.
func TestTheFirstDescentOverTheSectorIsAWholeThousandWhereOthersWait(t *testing.T) {
	first := func(others bool) int {
		a := sectored(39.346810, -104.849970, 13000, 116.8, 284.1)
		if others {
			a.near("FFT2350", 39.449443, -104.775659, 9000)
		}
		given, said := a.m.identifyingDescent(t.Context(), &recorder{}, a.state, a.input, nil, "")
		require.True(t, said)
		return given.AltitudeFt
	}
	assert.Equal(t, 11000, first(true))
	assert.Equal(t, 10900, first(false), "alone it comes down as far as the sector allows")
}

// FFT3156 was level at 11,000 with DAL1113 at 10,000 six miles away, and was brought down to the
// 10,900 it was owed. They were 900 feet apart on the finals for two minutes.
func TestTheRestOfADescentOverTheSectorWaitsForTheBase(t *testing.T) {
	owed := func(altitudeFt float64, assigned int, others, ground bool) (int, bool) {
		a := sectored(39.433484, -104.779953, altitudeFt, 83.5, 316.9)
		a.told(Assignment{AltitudeFt: assigned})
		a.state.WantedFt, a.state.WantedOverGround = 10900, ground
		if others {
			a.near("DAL1113", 39.437772, -104.646614, 10000)
		}
		rec := &recorder{}
		_, said, err := a.m.owedLevel(t.Context(), rec, a.state, a.input)
		require.NoError(t, err)
		for _, happened := range rec.Events {
			if happened.Kind == eventAltitudeIssued {
				issued, err := contract.DecodeEvent[altitudeIssued](contract.RoleApproach, happened)
				require.NoError(t, err)
				return issued.Assignment.AltitudeFt, said
			}
		}
		return 0, said
	}
	for _, ground := range []bool{true, false} {
		for _, altitudeFt := range []float64{10985, 11000} {
			_, said := owed(altitudeFt, 11000, true, ground)
			assert.False(t, said, "level at 11,000 it stays there")
			_, said = owed(altitudeFt, 11000, false, ground)
			assert.False(t, said, "and is not told a hundred feet when the other has gone")
		}
		level, said := owed(14000, 14000, true, ground)
		assert.True(t, said)
		assert.Equal(t, 11000, level)
		level, _ = owed(14000, 14000, false, ground)
		assert.Equal(t, 10900, level)
	}
}
