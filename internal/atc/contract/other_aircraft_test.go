package contract_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

type assignedLevels map[string]contract.LevelAssignment

func (assignedLevels) Assign(context.Context, contract.LevelAssignment) error { return nil }
func (l assignedLevels) Assigned(_ context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	assigned, found := l[flightID]
	return assigned, found, nil
}

func TestTheOthersAreAirborneNearAndGoingToTheirAssignedLevel(t *testing.T) {
	track := func(id string, altitudeFt float64) contract.Track {
		return contract.Track{ID: id, FlightID: id, LatitudeDeg: 45, LongitudeDeg: -75, AltitudeFtMSL: altitudeFt}
	}
	parked := track("parked", 400)
	parked.OnGround = true
	input := contract.Input{Flight: contract.FlightView{ID: "own"}}
	input.World.Tracks = []contract.Track{track("own", 9000), parked, track("far", 9000), track("climbing", 9000), track("level", 7000)}
	levels := assignedLevels{"climbing": {AltitudeFt: 12000, Station: "CYOW_DEP"}}

	others := contract.OthersAirborne(t.Context(), levels, input, func(track contract.Track) bool { return track.ID != "far" })

	require.Len(t, others, 2)
	assert.Equal(t, "climbing", others[0].Track.ID)
	assert.InDelta(t, 12000, others[0].TargetFt, 0)
	assert.Equal(t, "CYOW_DEP", others[0].Station)
	assert.True(t, others[0].LevelKnown)
	assert.InDelta(t, 7000, others[1].TargetFt, 0, "with no level assigned it is taken to stay where it is")
	assert.False(t, others[1].LevelKnown)
	assert.Len(t, contract.OthersAirborne(t.Context(), nil, input, func(contract.Track) bool { return true }), 3,
		"no record of levels is still a picture")
}

func TestTheFirstEncounterIsWithTheFirstAircraftTooClose(t *testing.T) {
	ownship := contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: -75, AltitudeFtMSL: 9000, HeadingDeg: 90, GroundspeedKts: 250}
	at := func(id string, altitudeFt float64) contract.OtherAircraft {
		return contract.OtherAircraft{TargetFt: altitudeFt, Track: contract.Track{ID: id, LatitudeDeg: 45, LongitudeDeg: -74.98,
			AltitudeFtMSL: altitudeFt, GroundTrackDeg: 90, GroundspeedKts: 250}}
	}
	minima := contract.Separation{LateralNM: 3}

	found, lost := minima.FirstOf(ownship, 9000, []contract.OtherAircraft{at("above", 12000), at("same", 9000)}, time.Minute)
	require.True(t, lost)
	assert.Equal(t, "same", found.Other.Track.ID)

	_, lost = minima.FirstOf(ownship, 9000, []contract.OtherAircraft{at("above", 12000)}, time.Minute)
	assert.False(t, lost)
}
