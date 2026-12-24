package flight_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// On 7 December ACA181, on Ottawa Ground's 121.9, heard Memphis Ground push a
// Delta flight back and Rome Ground taxi another pilot.
func TestAFrequencyIsHeardOnlyWithinRadioRange(t *testing.T) {
	now := time.Now()
	const ground = contract.FrequencyHz(121_900_000)
	at := func(id string, channel contract.FrequencyHz, latitude, longitude, altitudeFt float64, onGround bool) flight.Record {
		return flight.Record{ID: id, Connected: true, ActiveFrequencyHz: channel, ObservedAt: now,
			Ownship: contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude,
				AltitudeFtMSL: altitudeFt, OnGround: onGround}}
	}
	hears := func(listener, speaker flight.Record) bool {
		return listener.Hears(speaker, listener.ActiveFrequencyHz, flight.DefaultFreshness, now)
	}
	ottawa := at("ottawa", ground, 45.320, -75.665, 373, true)
	memphis := at(flight.SimulatedPrefix+"DAL1149", ground, 35.042, -89.977, 341, true)

	assert.True(t, hears(ottawa, at("near", ground, 45.326, -75.646, 366, true)), "the same field")
	assert.False(t, hears(ottawa, memphis))
	assert.False(t, hears(ottawa, at("rome", ground, 41.80, 12.25, 15, true)))
	assert.False(t, hears(at("denver", ground, 39.86, -104.67, 5400, true),
		at("springs", ground, 38.81, -104.70, 6187, true)), "a high field is still on the ground")
	assert.True(t, hears(ottawa, flight.Record{ID: "unplaced"}), "a position not known is heard")

	const centre = contract.FrequencyHz(124_375_000)
	assert.True(t, hears(at("a", centre, 45.4, -76.1, 35000, false), at("b", centre, 43.0, -82.0, 35000, false)),
		"across a centre, at its levels")
	const hf = contract.FrequencyHz(8_906_000)
	assert.True(t, hears(at("a", hf, 50, -20, 35000, false), at("b", hf, 40, -60, 35000, false)), "HF has no horizon")

	everyone := []flight.Record{ottawa, memphis}
	assert.False(t, flight.Audible(everyone, memphis.ID, ground, flight.DefaultFreshness, now),
		"nobody real hears Memphis, so it is worked as fast as it decides")
	assert.True(t, flight.Audible(everyone, ottawa.ID, ground, flight.DefaultFreshness, now))
	assert.Empty(t, flight.Listening(everyone, memphis.ID, ground, flight.DefaultFreshness, now))

	near := at("near", ground, 45.326, -75.646, 366, true)
	overheard := flight.Listening(append(everyone, near), ottawa.ID, ground, flight.DefaultFreshness, now)
	assert.Equal(t, []flight.Record{near}, overheard, "the others in range, and never the aircraft itself")
}
