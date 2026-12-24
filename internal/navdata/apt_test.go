package navdata_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A field with one runway, one taxiway crossing it and a gate, written in the
// rows X-Plane actually uses.
const smallField = `I
1100 Generated

1    100 0 0 CTST Test Field
1302 icao_code CTST
1302 datum_lat 45.0
1302 datum_lon -75.0
100 45.72 1 0 0.25 0 3 0  07 45.0000 -75.0100 0 0 3 0 0 0 25 45.0000 -74.9900 0 0 3 0 0 0
1053 121900 GND
1054 118800 TWR
1052 123150 Quebec Radio
1050 121150 ATIS
1201 45.0020 -75.0120 both 1
1201 45.0006 -75.0110 both 2
1201 45.0000 -75.0090 both 3
1201 44.9994 -75.0070 both 4
1202 1 2 twoway taxiway_C A
1202 2 3 twoway taxiway_C A
1204 departure 07,25
1204 arrival 07,25
1202 3 4 twoway taxiway_C A
1300 45.0025 -75.0125 90 gate jets Gate 1
1301 C airline
99
`

func parseField(t *testing.T, text string) *navdata.Airport {
	t.Helper()
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(text, navdata.Source{
		Kind: navdata.KindAirports, Origin: navdata.OriginGlobal, Label: "test",
	}, airports)
	airport := airports["CTST"]
	require.NotNil(t, airport, "CTST should have been parsed")
	return airport
}

func TestAirportHeaderAndMetadata(t *testing.T) {
	airport := parseField(t, smallField)
	assert.Equal(t, "CTST", airport.ICAO)
	assert.Equal(t, "Test Field", airport.Name)
	assert.Equal(t, 100.0, airport.ElevationFt)
	assert.InDelta(t, 45.0, airport.LatitudeDeg, 1e-9)
	assert.InDelta(t, -75.0, airport.LongitudeDeg, 1e-9)
}

func TestRunwayIsOnePavementWithTwoNames(t *testing.T) {
	airport := parseField(t, smallField)
	require.Len(t, airport.Surface.Runways, 1)
	runway := airport.Surface.Runways[0]
	assert.Equal(t, "07/25", runway.Name())
	assert.True(t, runway.Designates("07"))
	assert.True(t, runway.Designates("25"))
	assert.InDelta(t, 150, runway.WidthFt, 1)
}

// The row code alone types tower, arrival and departure alike, and types
// advisory services as controllers. v1 sent a pilot to the wrong controller
// because of it.
func TestPublishedNameDecidesTheServiceNotTheRowCode(t *testing.T) {
	airport := parseField(t, smallField)
	byName := map[string]navdata.Frequency{}
	for _, frequency := range airport.Frequencies {
		byName[frequency.Name] = frequency
	}

	assert.Equal(t, navdata.ServiceGround, byName["GND"].Service)
	assert.Equal(t, navdata.ServiceTower, byName["TWR"].Service)
	assert.Equal(t, navdata.ServiceATIS, byName["ATIS"].Service)

	// Typed 1052, which is clearance delivery. It is a radio service and no
	// controller works it.
	radio := byName["Quebec Radio"]
	assert.Equal(t, "1052", radio.Code)
	assert.Equal(t, navdata.ServiceAdvisory, radio.Service)
	assert.False(t, radio.Service.Controlled())

	role, controlled := byName["GND"].Service.Role()
	assert.True(t, controlled)
	assert.Equal(t, contract.RoleGround, role)
}

func TestFrequenciesReachTheCanonicalChannel(t *testing.T) {
	airport := parseField(t, smallField)
	for _, frequency := range airport.Frequencies {
		if frequency.Name == "GND" {
			assert.Equal(t, contract.FrequencyHz(121900000), frequency.Hz)
		}
	}
}

// apt.dat contains no holding positions. It says which segments lie in a
// runway's protected area, and the hold line is where that area begins.
func TestHoldingPositionsAreDerivedFromTheRunwayZone(t *testing.T) {
	airport := parseField(t, smallField)
	holds := map[string]contract.SurfaceNode{}
	for _, node := range airport.Surface.Nodes {
		if node.Kind == contract.SurfaceRunwayHold {
			holds[node.ID] = node
		}
	}
	// Node 2 joins a segment outside the zone to one inside it; node 3 joins
	// one inside to one outside. Both are boundaries and both are holds.
	require.Len(t, holds, 2, "the two zone boundaries are the holding positions")
	for _, hold := range holds {
		assert.True(t, hold.Runway == "07" || hold.Runway == "25",
			"a hold is named for the runway end it faces, got %q", hold.Runway)
	}
	// Node 1 is wholly outside and node 4 wholly outside; neither is a hold.
	for _, node := range airport.Surface.Nodes {
		if node.ID == "n1" || node.ID == "n4" {
			assert.Equal(t, contract.SurfaceTaxiway, node.Kind)
		}
	}
}

func TestTaxiwayNameIsTheNameNotTheWidthClass(t *testing.T) {
	airport := parseField(t, smallField)
	require.NotEmpty(t, airport.Surface.Edges)
	for _, edge := range airport.Surface.Edges {
		if edge.Taxiway != "" {
			assert.Equal(t, "A", edge.Taxiway,
				"taxiway_C is a width class C taxiway named A, not a taxiway called C")
		}
	}
}

func TestStandsAreJoinedToTheTaxiNetwork(t *testing.T) {
	airport := parseField(t, smallField)
	require.Len(t, airport.Stands, 1)
	assert.Equal(t, "Gate 1", airport.Stands[0].Name)
	assert.Equal(t, "gate", airport.Stands[0].Kind)
	assert.Equal(t, "C", airport.Stands[0].Width)

	var parking []contract.SurfaceNode
	for _, node := range airport.Surface.Nodes {
		if node.Kind == contract.SurfaceParking {
			parking = append(parking, node)
		}
	}
	require.Len(t, parking, 1)
	assert.Equal(t, "Gate 1", parking[0].Name)
	// What the stand takes travels with it, so Ground can send an aircraft to
	// one it fits.
	assert.Equal(t, "C", parking[0].Width)
	assert.Equal(t, airport.Stands[0].Classes, parking[0].Classes)
	assert.Equal(t, airport.Stands[0].Operation, parking[0].Operation)

	joined := false
	for _, edge := range airport.Surface.Edges {
		if edge.From == parking[0].ID || edge.To == parking[0].ID {
			joined = true
		}
	}
	assert.True(t, joined, "a gate nothing connects to is a gate nobody can taxi from")
}

func TestParsedSurfaceSatisfiesTheControllerContract(t *testing.T) {
	airport := parseField(t, smallField)
	assert.NoError(t, airport.Surface.Validate())
}

// A scenery package an operator installed describes the same field as the
// shipped data, and has to win.
func TestFirstSourceWinsSoCustomSceneryOverrides(t *testing.T) {
	custom := strings.Replace(smallField, "Test Field", "Custom Test Field", 1)
	airports := map[string]*navdata.Airport{}
	added := navdata.ParseAirports(custom, navdata.Source{
		Kind: navdata.KindAirports, Origin: navdata.OriginCustom, Label: "My Scenery",
	}, airports)
	assert.Equal(t, 1, added)

	repeat := navdata.ParseAirports(smallField, navdata.Source{
		Kind: navdata.KindAirports, Origin: navdata.OriginGlobal, Label: "Global Airports",
	}, airports)
	assert.Zero(t, repeat, "the global file must not replace an installed package")
	assert.Equal(t, "Custom Test Field", airports["CTST"].Name)
	assert.Equal(t, navdata.OriginCustom, airports["CTST"].Origin)
	assert.Equal(t, "My Scenery", airports["CTST"].Label)
}

// Most of the world's airports are a strip of grass. They must parse without a
// taxi network rather than being dropped.
func TestAirportWithNoTaxiNetworkStillParses(t *testing.T) {
	airport := parseField(t, `I

1 100 0 0 CTST Test Field
100 20 1 0 0.25 0 3 0  07 45.0 -75.01 0 0 3 0 0 0 25 45.0 -74.99 0 0 3 0 0 0
99
`)
	assert.Len(t, airport.Surface.Runways, 1)
	assert.Empty(t, airport.Surface.Nodes)
	assert.NoError(t, airport.Surface.Validate())
}

// CYUL publishes its VFR advisory service under the approach row code. The
// name says what it is, and an IFR arrival must not be handed to it.
func TestAVFRAdvisoryIsNotTheApproachPosition(t *testing.T) {
	airport := parseField(t, `I
1100 Generated

1    100 0 0 CTST Test Field
1055 134150 MONTREAL VFR ADVSY
1055 118900 MONTREAL ARR
99
`)
	byName := map[string]navdata.Frequency{}
	for _, frequency := range airport.Frequencies {
		byName[frequency.Name] = frequency
	}
	assert.Equal(t, navdata.ServiceAdvisory, byName["MONTREAL VFR ADVSY"].Service)
	assert.Equal(t, navdata.ServiceApproach, byName["MONTREAL ARR"].Service)
}
