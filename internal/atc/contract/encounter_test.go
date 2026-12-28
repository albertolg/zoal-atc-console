package contract_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// eastbound is an aircraft at 9,000 feet, and beside is one going the same way
// some miles ahead of it.
var eastbound = contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: -75, AltitudeFtMSL: 9000, HeadingDeg: 90, GroundspeedKts: 250}

func beside(id string, degreesEast, altitudeFt float64) contract.OtherAircraft {
	return contract.OtherAircraft{TargetFt: altitudeFt, Track: contract.Track{ID: id, FlightID: id, LatitudeDeg: 45,
		LongitudeDeg: -75 + degreesEast, AltitudeFtMSL: altitudeFt, GroundTrackDeg: 90, GroundspeedKts: 250}}
}

func TestALevelIsCheckedUntilItIsReachedAndAWhileBeyond(t *testing.T) {
	horizon := contract.LevelHorizon{Levelled: 3 * time.Minute, Longest: 15 * time.Minute}

	assert.Equal(t, 3*time.Minute, horizon.To(eastbound, 9000))
	assert.Equal(t, 5*time.Minute, horizon.To(eastbound, 13000), "two thousand feet a minute, up")
	assert.Equal(t, 5*time.Minute, horizon.To(eastbound, 5000), "and down")
	assert.Equal(t, 15*time.Minute, horizon.To(eastbound, 60000))
}

func TestALevelIsCheckedAgainstTheOthersOnlyInFlight(t *testing.T) {
	minima := contract.Separation{LateralNM: 3}
	horizon := contract.LevelHorizon{Levelled: 3 * time.Minute, Longest: 15 * time.Minute}
	asked := 0
	others := func(context.Context, contract.Input) []contract.OtherAircraft {
		asked++
		return []contract.OtherAircraft{beside("ahead", 0.03, 12000)}
	}
	input := contract.Input{}
	input.World.Ownship = eastbound

	found, lost := minima.AtLevel(t.Context(), input, 12000, horizon, others)
	require.True(t, lost)
	assert.Equal(t, "ahead", found.Other.Track.ID)
	_, lost = minima.AtLevel(t.Context(), input, 9000, horizon, others)
	assert.False(t, lost)
	assert.Equal(t, 2, asked)

	input.World.Ownship.OnGround = true
	_, lost = minima.AtLevel(t.Context(), input, 12000, horizon, others)
	assert.False(t, lost)
	input.World.Ownship = contract.AircraftState{AltitudeFtMSL: 9000}
	_, lost = minima.AtLevel(t.Context(), input, 12000, horizon, others)
	assert.False(t, lost, "nowhere known")
	assert.Equal(t, 2, asked, "and nobody asked who is near")
}

func TestWhereAnAircraftIsGoingAndWhatEndsAnEncounter(t *testing.T) {
	assert.InDelta(t, 9000, eastbound.HeadedFor(0, false), 0)
	assert.InDelta(t, 5000, eastbound.HeadedFor(5000, true), 0)
	assert.InDelta(t, 5000, contract.EncounterOverAt(5000, 0), 0)
	assert.InDelta(t, 12000, contract.EncounterOverAt(5000, 12000), 0, "the level owed, not the resolution")
}

func TestEachEncounterIsDueOnceOfEachKind(t *testing.T) {
	watch := contract.EncounterWatch{Danger: contract.TerminalProximity, Minima: contract.Separation{LateralNM: 3}, Within: 2 * time.Minute}
	// Two miles ahead at the same level is a loss; a few hundred metres is danger.
	loss, danger, apart := beside("loss", 0.047, 9000), beside("danger", 0.004, 9000), beside("apart", 0.047, 12000)
	input := contract.Input{Flight: contract.FlightView{ID: "own"}, Station: contract.StationView{ID: "CYOW_DEP"}}
	input.World.Ownship = eastbound
	due := func(told contract.EncountersTold, others ...contract.OtherAircraft) (ids []string, urgencies []bool) {
		for found, urgent := range watch.Due(input, 9000, others, told) {
			ids, urgencies = append(ids, found.Other.Track.ID), append(urgencies, urgent)
		}
		return ids, urgencies
	}

	ids, urgencies := due(contract.EncountersTold{}, loss, apart, danger)
	assert.Equal(t, []string{"loss", "danger"}, ids, "in the order they are listed")
	assert.Equal(t, []bool{false, true}, urgencies)

	ids, _ = due(contract.EncountersTold{All: []string{"loss", "danger"}}, loss, danger)
	assert.Equal(t, []string{"danger"}, ids, "one worked calmly is still alerted when it turns urgent")
	ids, _ = due(contract.EncountersTold{All: []string{"danger"}, Urgent: []string{"danger"}}, danger)
	assert.Empty(t, ids)

	// The aircraft ahead works nothing: the pair is worked through the one behind.
	behindLoss, behindDanger := beside("loss", -0.047, 9000), beside("danger", -0.004, 9000)
	behindLoss.Station, behindDanger.Station = "CYOW_DEP", "CYOW_DEP"
	ids, _ = due(contract.EncountersTold{}, behindLoss, behindDanger)
	assert.Equal(t, []string{"danger"}, ids, "a real alert is said to both")

	// Another position works the one behind. It is left to that position while there is
	// time, and no longer.
	closing := func(degreesEast float64) contract.OtherAircraft {
		other := beside("other", degreesEast, 9000)
		other.Station, other.Track.GroundspeedKts = "CZUL_CTR", 400
		return other
	}
	far, near := closing(-0.16), closing(-0.1)
	ids, _ = due(contract.EncountersTold{}, far)
	assert.Empty(t, ids, "theirs first")
	ids, _ = due(contract.EncountersTold{}, near)
	assert.Equal(t, []string{"other"}, ids, "still coming with under a minute left")
	far.Station = ""
	ids, _ = due(contract.EncountersTold{}, far)
	assert.Equal(t, []string{"other"}, ids, "nobody works it")

	for found := range watch.Due(input, 9000, []contract.OtherAircraft{loss, danger}, contract.EncountersTold{}) {
		assert.Equal(t, "loss", found.Other.Track.ID)
		break
	}
}

// UAL1047 was stopped at 12,000 ft over Denver with UAL1607 level there. UAL1607 had been
// given 11,000 in a call that was never said, and they met 0.41 miles apart.
func TestALevelIsTakenUntilTheAircraftAtItIsSeenLeavingIt(t *testing.T) {
	minima := contract.Separation{LateralNM: 3}
	horizon := contract.LevelHorizon{Levelled: 2 * time.Minute, Longest: 5 * time.Minute}
	input := contract.Input{}
	input.World.Ownship = contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: -75, AltitudeFtMSL: 14000, HeadingDeg: 90, GroundspeedKts: 250}
	given := func(rateFpm float64, known bool) func(context.Context, contract.Input) []contract.OtherAircraft {
		return func(context.Context, contract.Input) []contract.OtherAircraft {
			return []contract.OtherAircraft{{TargetFt: 11000, LevelKnown: known, Track: contract.Track{ID: "UAL1607",
				LatitudeDeg: 45, LongitudeDeg: -74.98, AltitudeFtMSL: 12000, GroundTrackDeg: 90, GroundspeedKts: 250, VerticalSpeedFpm: rateFpm}}}
		}
	}
	for name, tc := range map[string]struct {
		levelFt int
		rateFpm float64
		lost    bool
	}{
		"level, its descent not begun": {12000, 0, true},
		"climbing the wrong way":       {12000, 500, true},
		"seen descending":              {12000, -1500, false},
		"the one it was given":         {11000, 0, true},
		"one that nobody is at":        {13000, 0, false},
	} {
		_, lost := minima.AtLevel(t.Context(), input, tc.levelFt, horizon, given(tc.rateFpm, true))
		assert.Equal(t, tc.lost, lost, name)
	}
}
