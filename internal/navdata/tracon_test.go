package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func tracon(icao string, volumes ...navdata.Volume) navdata.Facility {
	return navdata.Facility{Name: icao, FacilityID: icao, ICAO: icao, Role: contract.RoleApproach,
		Published: "tracon", Airspace: volumes}
}

// Gran Canaria: atc.dat files a "TRACON" from 1,000 feet to FL460 over the
// whole Canaries centre. A terminal area is kept; the control area is not.
func TestATraconKeepsItsTerminalAreaAndNotAControlArea(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"GCLP": {ICAO: "GCLP", Name: "Gran Canaria", LatitudeDeg: 27.93, LongitudeDeg: -15.39},
	}
	terminal := towerSquare(27.93, -15.39, 0.5, 1000, 14500) // ~42 NM to a corner
	control := towerSquare(27.93, -15.39, 3.5, 14500, 46000) // ~290 NM to a corner
	facilities := navdata.BoundTerminals([]navdata.Facility{tracon("GCLP", terminal, control)}, airports)

	require.Len(t, facilities, 1)
	assert.Equal(t, []navdata.Volume{terminal}, facilities[0].Airspace)
	assert.False(t, facilities[0].Covers(30.09, -12.73, 34000), "FL340 at TERTO is the centre's")
}

// Europe's free-route areas are filed as TRACONs under no airport. Measured
// from their own middle they are hundreds of miles across, and go entirely.
func TestAFieldlessTraconReachingPastATerminalAreaIsDropped(t *testing.T) {
	free := tracon("LTAA", towerSquare(39, 35, 4, 30500, 66000))
	free.ICAO = ""
	assert.Empty(t, navdata.BoundTerminals([]navdata.Facility{free}, map[string]*navdata.Airport{}))
}

// Every other facility, and a TRACON within reach, is left alone.
func TestBoundTerminalsLeavesEverythingElse(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"KXYZ": {ICAO: "KXYZ", LatitudeDeg: 40, LongitudeDeg: -100},
	}
	centre := navdata.Facility{Name: "BIG", FacilityID: "ZXX", Role: contract.RoleCenter, Published: "ctr",
		Airspace: []navdata.Volume{towerSquare(40, -100, 6, 0, 60000)}}
	near := tracon("KXYZ", towerSquare(40, -100, 0.6, 0, 12500))
	facilities := navdata.BoundTerminals([]navdata.Facility{centre, near}, airports)
	assert.Equal(t, []navdata.Facility{centre, near}, facilities)
}
