package tower_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// closeParallels is a field shaped like Incheon's 33L and 33R: two parallels
// about four hundred metres apart.
func closeParallels() contract.Surface {
	west := []contract.RunwayEnd{
		{Ident: "15R", LatitudeDeg: 37.4818, LongitudeDeg: 126.4363},
		{Ident: "33L", LatitudeDeg: 37.4542, LongitudeDeg: 126.4608},
	}
	east := []contract.RunwayEnd{
		{Ident: "15L", LatitudeDeg: west[0].LatitudeDeg + 0.0026, LongitudeDeg: west[0].LongitudeDeg + 0.0029},
		{Ident: "33R", LatitudeDeg: west[1].LatitudeDeg + 0.0026, LongitudeDeg: west[1].LongitudeDeg + 0.0029},
	}
	return contract.Surface{AirportID: "RKSI", Name: "Seoul Incheon Intl", Runways: []contract.Runway{
		{Ends: west, WidthFt: 200}, {Ends: east, WidthFt: 200},
	}}
}

// across is a point beside 33L's centreline, metres toward 33R (negative:
// the other side), alongNM miles of runway in from the 33L threshold — where
// a 33R departure starts its roll, since the two thresholds are abeam.
func across(metres float64) contract.WorldView { return acrossAt(metres, 300) }

func acrossAt(metres, along float64) contract.WorldView {
	runway := closeParallels().Runways[0].Ends
	cos := math.Cos(runway[1].LatitudeDeg * math.Pi / 180)
	dx := (runway[0].LongitudeDeg - runway[1].LongitudeDeg) * 111320 * cos
	dy := (runway[0].LatitudeDeg - runway[1].LatitudeDeg) * 110540
	length := math.Hypot(dx, dy)
	ux, uy := dx/length, dy/length
	// From the 33L threshold toward 15R, then across toward the east runway:
	// the right of that direction.
	nx, ny := uy, -ux
	x, y := ux*along+nx*metres, uy*along+ny*metres
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg:  runway[1].LatitudeDeg + y/110540,
		LongitudeDeg: runway[1].LongitudeDeg + x/(111320*cos),
		OnGround:     true,
	}}
}

func incheonTower(t *testing.T) *scenario.Harness {
	t.Helper()
	return working(t, "RKSI", "RKSI_TWR", tower.Dependencies{
		Model: judging("contact", 0.95, nil),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return closeParallels(), true, nil
		}),
		Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 240, SpeedKts: 8}),
	})
}

// Out of Incheon AC21 was taxied to 33R across 33L. Tower cleared "cross
// runway three three left", handed it back to Ground at the 33R hold line,
// and Ground sent it straight back (T32). The departure runway is the next
// one: the crossing stops there, and Tower keeps the aircraft to depart
// (FAA JO 7110.65 3-7-2).
func TestACrossingToTheNextRunwayHoldsShortThereAndStaysWithTower(t *testing.T) {
	h := incheonTower(t)
	_, err := h.Coordination(context.Background(), lentToCross("33L", "33R"))
	require.NoError(t, err)
	h.World(across(-120))

	crossed := checksIn(t, h)
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway three three left, hold short of runway three three right.",
		crossed.Transmission.Text)

	_, err = h.World(across(0)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	beyond, err := h.World(across(250)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, beyond.Transmission, "no 'contact Ground' at the departure runway")
	state := towerState(t, h)
	assert.Empty(t, state.HandedTo)
	assert.Empty(t, state.HoldsPavement, "33L is given back")
	assert.Equal(t, "33R", state.ExpectedRunway)

	sent := beyond.Coordination
	require.Len(t, sent, 1)
	assert.Equal(t, "tower.taxi_complete", sent[0].Kind)
	assert.Equal(t, contract.RoleGround, sent[0].To)
}

// Parallels further apart than that — Toronto's 33L and 33R are a kilometre
// apart — still leave a taxi between them, and the crossing still goes back
// to Ground.
func TestACrossingWithATaxiStillToGoIsHandedBack(t *testing.T) {
	h, _ := ottawa(t, judging("contact", 0.95, nil))
	_, err := h.Coordination(context.Background(), lentToCross("07", "14"))
	require.NoError(t, err)
	crossed := checksIn(t, h)
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway zero seven.", crossed.Transmission.Text,
		"an intersecting runway is not the next one along")
}

// getsAcross taxis an aircraft over the runway, 1,900 metres along it and far
// from its departure end, and is what it is told on the other side.
func getsAcross(t *testing.T, h *scenario.Harness) atcruntime.Result {
	t.Helper()
	_, err := h.World(acrossAt(0, 1900)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	beyond, err := h.World(acrossAt(250, 1900)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, beyond.Transmission)
	return beyond
}

// Crossing at midfield, 33R's departure end is still a long taxi away, and
// that taxi is Ground's: the crossing is the plain one and the aircraft goes
// back to Ground as before.
func TestACrossingFarFromTheDepartureEndIsHandedBack(t *testing.T) {
	h := incheonTower(t)
	_, err := h.Coordination(context.Background(), lentToCross("33L", "33R"))
	require.NoError(t, err)
	h.World(acrossAt(-120, 1900))

	crossed := checksIn(t, h)
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway three three left.", crossed.Transmission.Text)

	beyond := getsAcross(t, h)
	assert.Contains(t, beyond.Transmission.Text, "contact Ground")
}

func incheonTowerHearing(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, "RKSI", "RKSI_TWR", tower.Dependencies{
		Model: model,
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return closeParallels(), true, nil
		}),
		Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 330, SpeedKts: 8}),
	})
}

// Out of Incheon AC21 called "hold short of runway 33R" at the 33L hold line
// and was cleared across 33L with nothing said about the runway it had named
// (T33). The correction comes first.
func TestAPilotNamingTheWrongRunwayAtTheCrossingIsCorrected(t *testing.T) {
	h := incheonTowerHearing(t, judging("contact", 0.95, map[string]string{"runway": "33R"}))
	_, err := h.Coordination(context.Background(), lentToCross("33L", "33R"))
	require.NoError(t, err)
	h.World(across(-120))

	result, err := h.Pilot(context.Background(), "tower, test one two three, hold short of runway three three right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative, you are holding short of runway three three left, "+
		"cross runway three three left, hold short of runway three three right.", result.Transmission.Text)
}

// Ready for 33R from the 33L hold line is never a clearance onto 33R. The
// pilot is told where they are, and nothing is cleared.
func TestADepartureRequestFromAnotherRunwaysHoldIsCorrectedNotCleared(t *testing.T) {
	h := incheonTowerHearing(t, judging("departure_request", 0.95, map[string]string{"runway": "33R"}))
	h.World(across(-120))

	result, err := h.Pilot(context.Background(), "tower, test one two three, holding short three three right, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative, you are holding short of runway three three left, not runway three three right.",
		result.Transmission.Text)
	assert.Nil(t, towerState(t, h).Clearance)
	assert.Empty(t, towerState(t, h).HoldsPavement)
}

// At the runway it names, nothing is corrected.
func TestADepartureRequestAtTheRightRunwayIsUnchanged(t *testing.T) {
	h := incheonTowerHearing(t, judging("departure_request", 0.95, map[string]string{"runway": "33R"}))
	h.World(across(330))

	result, err := h.Pilot(context.Background(), "tower, test one two three, holding short three three right, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "negative")
	assert.Contains(t, result.Transmission.Text, "runway three three right")
}
