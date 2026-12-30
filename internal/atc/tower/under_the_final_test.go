package tower_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// underTheFinal is O'Hare with RPA3436 where it was cleared off 22L at minute
// 114.5 of kord/23. The final to 28C passes over 22L 600 metres from its start, a third of a
// mile out.
func underTheFinal(t *testing.T) *ohareTower {
	o := worksOHare(t, board{"RPA3436": "LOTTE"})
	o.field.Runways = append(o.field.Runways, contract.Runway{WidthFt: 200, Ends: []contract.RunwayEnd{
		{Ident: "10C", LatitudeDeg: 41.9656933, LongitudeDeg: -87.9315484}, {Ident: "28C", LatitudeDeg: 41.9657607, LongitudeDeg: -87.8918053},
	}})
	o.lined("RPA3436", "22L")
	own := &o.flights["RPA3436"].track
	own.LatitudeDeg, own.LongitudeDeg = 41.972219, -87.881174
	return o
}

// UAL467 passed 158 feet over RPA3436 on its roll. It is held now until UAL467 has gone
// over the runway, and goes without calling again.
func TestADepartureWaitsForAnArrivalToPassOverItsRunway(t *testing.T) {
	o := underTheFinal(t)
	o.flies("UAL467", 41.96590, -87.81091, 1866, 269.9, 143)
	heard := o.says("RPA3436", true)
	require.Contains(t, heard, "hold short of runway two two left")
	require.Contains(t, heard, "landing traffic")
	require.NoError(t, o.flights["RPA3436"].h.Played(t.Context()))

	o.flies("UAL467", 41.96582, -87.88160, 861, 269.9, 142)
	assert.Empty(t, o.says("RPA3436", false), "not over it yet")

	o.flies("UAL467", 41.96581, -87.89043, 735, 269.9, 142)
	assert.Contains(t, o.says("RPA3436", false), "cleared for takeoff")
}

// The gap in a stream of arrivals: one far enough out does not hold it. Nor does one to a
// runway nobody passes over 22L for.
func TestADepartureGoesBeforeAnArrivalThatIsFarEnoughOut(t *testing.T) {
	for name, arrival := range map[string][3]float64{
		"4.7 miles from the runway": {41.96590, -87.7820, 269.9},
		"to 27L":                    {41.98390, -87.8500, 270},
	} {
		t.Run(name, func(t *testing.T) {
			o := underTheFinal(t)
			o.flies("UAL467", arrival[0], arrival[1], 1800, arrival[2], 143)
			assert.Contains(t, o.says("RPA3436", true), "cleared for takeoff")
		})
	}
}

// An arrival to 10C lands toward 22L and would go around over it. A departure off 22L waits
// until it has slowed down.
func TestADepartureWaitsForAnArrivalThatWouldGoAroundOverItsPath(t *testing.T) {
	o := underTheFinal(t)
	o.flies("UAL467", 41.96560, -87.9800, 1400, 89.9, 143)
	require.Contains(t, o.says("RPA3436", true), "hold short of runway two two left, landing traffic")
	require.NoError(t, o.flights["RPA3436"].h.Played(t.Context()))

	o.flies("UAL467", 41.96570, -87.9200, 700, 89.9, 140)
	assert.Empty(t, o.says("RPA3436", false), "over its runway, and could go around")

	o.flies("UAL467", 41.96573, -87.9050, 668, 89.9, 30)
	o.flights["UAL467"].track.OnGround = true
	assert.Contains(t, o.says("RPA3436", false), "cleared for takeoff")
}
