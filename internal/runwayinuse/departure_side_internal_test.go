package runwayinuse

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// denverStand is a gate on its concourses, denverCargo a stand west of every runway.
var (
	denverStand = geo.At(39.8584, -104.6737)
	denverCargo = geo.At(39.8600, -104.7000)
)

// denverDeparting is Denver with the start of some of its departures as published, and
// taxiways from its gates to the four runways it departs from: round the south end of
// 34R to 34L, and round the north end of 17R to 17L. The cargo stand reaches 34L alone.
func denverDeparting() *navdata.Airport {
	airport := denver()
	leg := func(path, fix string, course int) contract.ProcedureLeg {
		return contract.ProcedureLeg{Path: path, Fix: fix, CourseDeg: course}
	}
	sid := func(ident string, segments ...contract.ProcedureSegment) contract.Procedure {
		procedure := contract.Procedure{Kind: contract.ProcedureSID, Ident: ident}
		for _, segment := range segments {
			segment.Kind = contract.SegmentRunway
			procedure.Runways = append(procedure.Runways, segment.Runways...)
			procedure.Segments = append(procedure.Segments, segment)
		}
		return procedure
	}
	off := func(legs []contract.ProcedureLeg, runways ...string) contract.ProcedureSegment {
		return contract.ProcedureSegment{Runways: runways, Legs: legs}
	}
	north, south := []string{"34L", "34R"}, []string{"17L", "17R"}
	airport.Procedures = []contract.Procedure{
		sid("EPKEE7", off([]contract.ProcedureLeg{leg("VA", "", 353), leg("DF", "KIDNG", 0)}, north...),
			off([]contract.ProcedureLeg{leg("VI", "", 173), leg("CF", "GISTT", 118), leg("TF", "MLHOS", 0)}, south...)),
		sid("CONNR8", off([]contract.ProcedureLeg{leg("VA", "", 353), leg("DF", "FOAMS", 0)}, north...),
			off([]contract.ProcedureLeg{leg("VA", "", 173), leg("DF", "FOAMS", 0)}, south...)),
		sid("SLEEK2", off([]contract.ProcedureLeg{leg("VA", "", 353), leg("VM", "", 353), leg("DF", "FOAMS", 0)}, north...)),
		sid("CHUWY1", off([]contract.ProcedureLeg{leg("DF", "NKATA", 0), leg("TF", "YOKES", 0)}, north...)),
		sid("VECTOR", off([]contract.ProcedureLeg{leg("VA", "", 353), leg("VM", "", 263)}, north...)),
		sid("ONLY34L", off([]contract.ProcedureLeg{leg("DF", "KIDNG", 0)}, "34L")),
		sid("ONLY34R", off([]contract.ProcedureLeg{leg("VM", "", 353)}, "34R")),
		sid("LOST1", off([]contract.ProcedureLeg{leg("DF", "NOWHERE", 0)}, north...)),
	}
	node := func(id string, latitude, longitude float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	airport.Surface.Nodes = []contract.SurfaceNode{
		node("stand", denverStand.LatitudeDeg, denverStand.LongitudeDeg),
		node("at 34R", 39.8641, -104.6860), node("south of 34R", 39.8600, -104.6872), node("at 34L", 39.8519, -104.6954),
		node("at 17R", 39.86125, -104.6613), node("north of 17R", 39.8635, -104.6602), node("at 17L", 39.8649, -104.6425),
		node("cargo", denverCargo.LatitudeDeg, denverCargo.LongitudeDeg), node("west of 34L", 39.8519, -104.6978),
		node("on 34L", 39.8519, -104.6966),
	}
	for _, edge := range [][2]string{{"stand", "at 34R"}, {"at 34R", "south of 34R"}, {"south of 34R", "at 34L"},
		{"stand", "at 17R"}, {"at 17R", "north of 17R"}, {"north of 17R", "at 17L"},
		{"cargo", "west of 34L"}, {"west of 34L", "on 34L"}, {"on 34L", "at 34L"}} {
		airport.Surface.Edges = append(airport.Surface.Edges, contract.SurfaceEdge{From: edge[0], To: edge[1]})
	}
	return airport
}

// departing is the field in one wind, with the fixes those departures are flown over
// and Denver's magnetic variation.
func departing(t *testing.T, airport *navdata.Airport, wind int) *Fields {
	t.Helper()
	sources := []navdata.Fingerprint{{Kind: navdata.KindAirports, Label: "test"}}
	s := &shelf{chunks: map[string][]byte{}, manifest: navdata.Manifest{DatasetID: navdata.DatasetID(navdata.Cycle{}, sources),
		ParserVersion: navdata.ParserVersion, SchemaVersion: navdata.SchemaVersion, Sources: sources}}
	put := func(kind navdata.Kind, key string, value any) {
		body, ref, err := navdata.EncodeChunk(kind, key, value)
		require.NoError(t, err)
		s.chunks[key], s.manifest.Chunks = body, append(s.manifest.Chunks, ref)
	}
	put(navdata.KindAirports, airport.ICAO, airport)
	put(navdata.KindAirports, "index", map[string]any{"airports": []navdata.AirportSummary{{ICAO: airport.ICAO}}})
	declination := make([]float32, 360*181)
	for i := range declination {
		declination[i] = 8
	}
	put(navdata.KindFacilities, "navigation", navdata.Navigation{Declination: declination, Fixes: []navdata.Fix{
		{Ident: "KIDNG", LatitudeDeg: 39.810464, LongitudeDeg: -104.394328}, {Ident: "FOAMS", LatitudeDeg: 39.842789, LongitudeDeg: -104.905611},
		{Ident: "NKATA", LatitudeDeg: 40.038386, LongitudeDeg: -104.692844}, {Ident: "YOKES", LatitudeDeg: 40.576933, LongitudeDeg: -104.237261},
		{Ident: "GISTT", LatitudeDeg: 39.765972, LongitudeDeg: -104.583639}, {Ident: "MLHOS", LatitudeDeg: 39.726817, LongitudeDeg: -104.396456},
	}})
	dataset, err := navdata.Open(t.Context(), s)
	require.NoError(t, err)
	f, err := New(dataset, reporting(0, wind, 12), &memoryDecisions{}, Config{Classes: func(context.Context, string) string { return "jets" }}, nil)
	require.NoError(t, err)
	return f
}

func given(t *testing.T, f *Fields, sid, planned string, at geo.Point) string {
	t.Helper()
	inUse, found, err := f.InUse(t.Context(), "KDEN", contract.RunwayQuery{Operation: contract.RunwayDeparture,
		FlightID: "departure", AircraftType: "B738", Position: &at, Procedure: sid, Runway: planned})
	require.NoError(t, err)
	require.True(t, found)
	return inUse.Runway
}

// A departure gets the parallel on the side its SID turns to, whatever it planned. In
// kden/3 the eastbound were recorded off 34L, and the westbound off 25 got 34R.
func TestADepartureLeavesFromTheSideItsSIDTurnsTo(t *testing.T) {
	const north, south = 340, 170
	for name, c := range map[string]struct {
		wind         int
		sid, planned string
		want         string
	}{
		"right, planned the left":                 {north, "EPKEE7", "34L", "34R"},
		"right, planned the right":                {north, "EPKEE7", "34R", "34R"},
		"left, planned a runway not in use":       {north, "CONNR8", "25", "34L"},
		"left, planned none":                      {north, "CONNR8", "", "34L"},
		"left on a published heading":             {north, "VECTOR", "34R", "34L"},
		"left, going south":                       {south, "EPKEE7", "34L", "17L"},
		"right, going south":                      {south, "CONNR8", "17L", "17R"},
		"straight until the controller turns it":  {north, "SLEEK2", "34L", "34L"},
		"straight for more than eight miles":      {north, "CHUWY1", "34L", "34L"},
		"over a fix nobody publishes":             {north, "LOST1", "34L", "34L"},
		"published for the other runway only":     {north, "ONLY34L", "34L", "34L"},
		"no departure procedure, the nearest":     {north, "", "", "34R"},
		"a procedure not published, the planned":  {north, "NOSUCH1", "34L", "34L"},
		"one departure runway in the flow in use": {260, "EPKEE7", "34L", "25"},
		"straight, planned a runway not in use":   {north, "SLEEK2", "25", "34R"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, given(t, departing(t, denverDeparting(), c.wind), c.sid, c.planned, denverStand))
		})
	}
}

// It is not sent across a runway for it, and its runway is the same wherever on its
// way it is asked for: an aircraft that is taxiing is not moved.
func TestADepartureIsNotSentAcrossARunwayToItsSide(t *testing.T) {
	airport := denverDeparting()
	f := departing(t, airport, 340)
	for _, node := range airport.Surface.Nodes {
		switch node.ID {
		case "cargo", "west of 34L", "on 34L":
			assert.Equal(t, "34L", given(t, f, "EPKEE7", "34L", node.Position()), node.ID)
		case "at 17R", "north of 17R", "at 17L":
		default:
			assert.Equal(t, "34R", given(t, f, "EPKEE7", "34L", node.Position()), node.ID)
			assert.Equal(t, "34L", given(t, f, "CONNR8", "34R", node.Position()), node.ID)
		}
	}
	airport.Surface.Edges = nil
	assert.Equal(t, "34L", given(t, departing(t, airport, 340), "EPKEE7", "34L", denverStand), "no taxiways to tell by")
}

// Of three parallels a departure is moved only as far as its half: from the far side to
// the middle one.
func TestADepartureMovesNoFurtherThanItsHalf(t *testing.T) {
	airport := withUses(denverDeparting(), RunwayUses{Departures: []string{"34L", "34R", "35L"}})
	f := departing(t, airport, 340)
	require.Len(t, usesFor(airport, "North", contract.RunwayQuery{Operation: contract.RunwayDeparture}, "", nil), 3)
	for i := range airport.Procedures {
		airport.Procedures[i].AllRunways = true
	}
	at := denverStand
	query := contract.RunwayQuery{Operation: contract.RunwayDeparture, Procedure: "EPKEE7", Position: &at}
	for planned, want := range map[string]string{"34L": "34R", "34R": "34R", "35L": "35L"} {
		assert.Equal(t, want, f.onItsSide(t.Context(), airport, "North", query, "", navdata.FlowRule{Runway: planned}).Runway, planned)
	}
}
