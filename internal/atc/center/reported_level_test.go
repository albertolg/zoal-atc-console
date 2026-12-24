package center_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// C106. NER12 out of Washington on 17 December had no strip: "new flight" had
// been pressed just after takeoff. It checked in with Washington Center at
// 19,800 feet on the way to flight level three five zero, and every centre
// after that held 19,800 as the level it was assigned.

// changing is an aircraft climbing or descending at a rate.
func changing(view contract.WorldView, fpm float64) contract.WorldView {
	view.Ownship.VerticalSpeedFpm = fpm
	return view
}

// checkingIn is a Montreal Center with a level record and no strip, and an
// aircraft about to report a level.
func checkingIn(t *testing.T, book *levelBook, reported string, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"altitude_ft": reported}),
		Airspace: airspace(), Levels: book,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	return h.Tune(centreChannel).World(world)
}

func fromDeparture(altitudeFt int) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]any{"callsign": "TEST123", "altitudeFt": altitudeFt})
	return contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter, Payload: payload,
	}
}

// handedOn is the level this centre tells Toronto, across the boundary.
func handedOn(t *testing.T, h *scenario.Harness, altitudeFt, fpm float64) int {
	t.Helper()
	h.Advance(flown).World(changing(flying(-81, altitudeFt, 270), fpm))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	var sent struct {
		AltitudeFt int `json:"altitudeFt"`
	}
	require.NoError(t, json.Unmarshal(result.Coordination[0].Payload, &sent))
	return sent.AltitudeFt
}

func TestALevelReportedOnTheWayThroughIsNotHandedOn(t *testing.T) {
	for name, at := range map[string]struct{ altitudeFt, fpm float64 }{
		"level at cruise": {34000, 0},
		"still climbing":  {28000, 2500},
		"easing off":      {28000, 250},
	} {
		t.Run(name, func(t *testing.T) {
			h := checkingIn(t, newLevelBook(), "19800", changing(flying(-74, 19800, 270), at.fpm))
			_, err := h.Pilot(context.Background(), "Montreal, flight level one niner eight")
			require.NoError(t, err)

			assert.Zero(t, handedOn(t, h, at.altitudeFt, at.fpm),
				"nobody assigned a level, and the one reported is behind the aircraft")
		})
	}
}

func TestALevelReportedAndHeldIsHandedOn(t *testing.T) {
	h := checkingIn(t, newLevelBook(), "34000", flying(-74, 34000, 270))
	_, err := h.Pilot(context.Background(), "Montreal, flight level three four zero")
	require.NoError(t, err)

	assert.Equal(t, 34000, handedOn(t, h, 34000, 0))
}

func TestALevelReportedAsTheOneClimbedToIsHandedOn(t *testing.T) {
	// Easing off on the way up, as NER12 did, changes nothing.
	for name, fpm := range map[string]float64{"climbing": 2500, "easing off": 250} {
		t.Run(name, func(t *testing.T) {
			h := checkingIn(t, newLevelBook(), "34000", changing(flying(-74, 19800, 270), fpm))
			_, err := h.Pilot(context.Background(), "Montreal, climbing flight level three four zero")
			require.NoError(t, err)

			assert.Equal(t, 34000, handedOn(t, h, 28000, fpm))
		})
	}
}

// Departure said where the aircraft was going, and the pilot saying where it
// is does not replace that.
func TestTheLevelDepartureHandsOverOutlastsTheOneReportedPassing(t *testing.T) {
	h := checkingIn(t, newLevelBook(), "19800", changing(flying(-74, 19300, 270), 2500))
	_, err := h.Coordination(context.Background(), fromDeparture(34000))
	require.NoError(t, err)
	h.Advance(20 * time.Second).World(changing(flying(-74, 19800, 270), 2500))
	_, err = h.Pilot(context.Background(), "Montreal, flight level one niner eight")
	require.NoError(t, err)

	assert.Nil(t, centerState(t, h).Assigned, "it is not a level this position gave")
	assert.Equal(t, 34000, handedOn(t, h, 28000, 2500))
}

// besideACRJ is NER12 as Boston saw it: level at its cruise, and a regional jet
// climbing through 14,400 feet a mile away the same way. Nobody has recorded a
// level for the jet, so it is read two minutes up its climb, at 19,400.
func besideACRJ() contract.WorldView {
	view := participant(flying(-74, 35000, 90), "jet", 120, 1, 14400, 80, 300)
	view.Tracks[0].VerticalSpeedFpm = 2500
	return view
}

// Boston's half: a level that came down the line of centres, that nobody
// recorded giving and the aircraft is nowhere near, is not where it is going.
func TestAHandedLevelNobodyGaveIsNotSeparatedOn(t *testing.T) {
	book := newLevelBook()
	h := checkingIn(t, book, "35000", flying(-74, 35000, 90))
	_, err := h.Coordination(context.Background(), handedBy("CZYZ_CTR", map[string]any{
		"callsign": "TEST123", "altitudeFt": 19800,
	}))
	require.NoError(t, err)
	result, err := h.Pilot(context.Background(), "Montreal, flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact.", result.Transmission.Text)

	h.Advance(90 * time.Second).World(besideACRJ())
	for range 3 {
		result, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "descend", "twenty thousand feet above the traffic")
		}
		h.Advance(10 * time.Second)
	}
	assert.Zero(t, centerState(t, h).WantedFt, "and nothing is owed to it")
}

// A level the last centre did give stands before the aircraft has started down
// to it.
func TestAHandedLevelSomebodyGaveIsSeparatedOn(t *testing.T) {
	book := newLevelBook()
	h := checkingIn(t, book, "35000", flying(-74, 35000, 90))
	_, err := h.Coordination(context.Background(), handedBy("CZYZ_CTR", map[string]any{
		"callsign": "TEST123", "altitudeFt": 19000,
	}))
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "Montreal, flight level three five zero")
	require.NoError(t, err)
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "flight-1", AltitudeFt: 19000, Station: "CZYZ_CTR", At: time.Unix(1, 0)}))

	h.Advance(90 * time.Second).World(besideACRJ())
	said, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "traffic")
}
