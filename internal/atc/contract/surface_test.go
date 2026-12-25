package contract_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A runway's name arrives from a speech transcript, so the many ways it can be
// written have to reduce to one thing before anything compares them.
func TestRunwayNamesReduceToOneForm(t *testing.T) {
	same := map[string][]string{
		"07":    {"07", "7", "runway 7", "RWY 07", " rwy  7 "},
		"07L":   {"07L", "7L", "runway 7 left", "RW 07 LEFT"},
		"14/32": {"14/32", "runway 14/32"},
		"32":    {"32", "runway 32"},
		"":      {"", "   ", "the active"},
		"09C":   {"9C", "runway 9 center", "09 centre"},
	}
	for want, spellings := range same {
		for _, spelling := range spellings {
			assert.Equal(t, want, contract.NormalizeRunway(spelling), "%q", spelling)
		}
	}
}

// A pair with one end missing is refused rather than reduced to the end that
// survived, which could name the wrong pavement.
func TestAHalfWrittenRunwayPairNamesNoRunway(t *testing.T) {
	assert.Empty(t, contract.NormalizeRunway("15L/"), "the far end was lost")
	assert.Empty(t, contract.NormalizeRunway("/33R"), "the near end was lost")
	assert.Empty(t, contract.NormalizeRunway("15L/33R/"), "and a slash with nothing past it")
}

func TestARunwayAnswersToEitherEnd(t *testing.T) {
	runway := contract.Runway{Ends: []contract.RunwayEnd{{Ident: "14"}, {Ident: "32"}}}
	for _, name := range []string{"14", "32", "14/32", "runway 32"} {
		assert.True(t, runway.Designates(name), "%q", name)
	}
	for _, name := range []string{"07", "13", "", "32/14"} {
		assert.False(t, runway.Designates(name), "%q", name)
	}
}

// Parallels are two runways. Each end keeps its letter, so that a hold on one
// is never a hold on the other.
func TestParallelRunwaysKeepTheirOwnNames(t *testing.T) {
	assert.Equal(t, "15L/33R", contract.NormalizeRunway("15L/33R"))
	assert.Equal(t, "15L/33R", contract.PavementName("33R/15L"), "either end first, one pavement")
	assert.NotEqual(t, contract.PavementName("15L/33R"), contract.PavementName("15R/33L"))
	assert.Equal(t, "07/25", contract.PavementName("25/07"), "a runway without parallels is unchanged")

	left := contract.RunwayHold{Facility: "CYYZ", Runway: "15L/33R"}
	right := contract.RunwayHold{Facility: "CYYZ", Runway: "15R/33L"}
	assert.NotEqual(t, left.Key(), right.Key(), "a hold on one parallel is not a hold on the other")

	field := contract.Surface{Runways: []contract.Runway{
		{Ends: []contract.RunwayEnd{{Ident: "15L"}, {Ident: "33R"}}},
		{Ends: []contract.RunwayEnd{{Ident: "15R"}, {Ident: "33L"}}},
	}}
	found, ok := field.FindRunway("15R/33L")
	assert.True(t, ok)
	assert.Equal(t, "15R/33L", found.Name())
	found, ok = field.FindRunway("33R")
	assert.True(t, ok)
	assert.Equal(t, "15L/33R", found.Name())
}

// aUsableDiagram is a valid diagram. A diagram is checked where it is loaded,
// so that a controller can rely on its edges and hold points resolving; each
// case below breaks one thing.
func aUsableDiagram() contract.Surface {
	return contract.Surface{
		AirportID: "CYYZ",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "15L", LatitudeDeg: 43.65, LongitudeDeg: -79.62},
				{Ident: "33R", LatitudeDeg: 43.68, LongitudeDeg: -79.60},
			}},
		},
		Nodes: []contract.SurfaceNode{
			{ID: "G12", Kind: contract.SurfaceParking, LatitudeDeg: 43.67, LongitudeDeg: -79.61},
			{ID: "A", Kind: contract.SurfaceTaxiway, LatitudeDeg: 43.66, LongitudeDeg: -79.61},
			{ID: "H15L", Kind: contract.SurfaceRunwayHold, Runway: "15L", LatitudeDeg: 43.65, LongitudeDeg: -79.62},
		},
		Edges: []contract.SurfaceEdge{
			{From: "G12", To: "A", Taxiway: "B"},
			{From: "A", To: "H15L", Taxiway: "B"},
		},
	}
}

func TestADiagramThatResolvesIsAccepted(t *testing.T) {
	diagram := aUsableDiagram()
	require.NoError(t, diagram.Validate())
}

func TestADiagramWithAHoleInItIsRefused(t *testing.T) {
	// The error names the field and the node or runway at fault.
	tests := []struct {
		name   string
		break_ func(surface *contract.Surface)
		want   string
	}{
		{
			name:   "no field",
			break_: func(s *contract.Surface) { s.AirportID = "  " },
			want:   `atc contract: surface airport id is required`,
		},
		{
			name:   "a runway with one end",
			break_: func(s *contract.Surface) { s.Runways[0].Ends = s.Runways[0].Ends[:1] },
			want:   `atc contract: CYYZ runway "15L" needs exactly two ends`,
		},
		{
			name:   "a runway whose two ends are the same",
			break_: func(s *contract.Surface) { s.Runways[0].Ends[1].Ident = "RUNWAY 15 LEFT" },
			// Written out in full it is still 15L.
			want: `atc contract: CYYZ runway "15L/RUNWAY 15 LEFT" has two identical ends`,
		},
		{
			name:   "a runway end off the earth",
			break_: func(s *contract.Surface) { s.Runways[0].Ends[0].LatitudeDeg = 91 },
			want:   `atc contract: CYYZ runway end 15L is off the earth`,
		},
		{
			name:   "a runway end with no position at all",
			break_: func(s *contract.Surface) { s.Runways[0].Ends[0].LatitudeDeg = math.NaN() },
			want:   `atc contract: CYYZ runway end 15L has a non-finite position`,
		},
		{
			name:   "a node with no identifier",
			break_: func(s *contract.Surface) { s.Nodes[0].ID = " " },
			want:   `atc contract: CYYZ has a surface node with no id`,
		},
		{
			name: "two nodes with one identifier",
			break_: func(s *contract.Surface) {
				s.Nodes = append(s.Nodes, contract.SurfaceNode{ID: "A", Kind: contract.SurfaceTaxiway})
			},
			want: `atc contract: CYYZ has duplicate surface node "A"`,
		},
		{
			name:   "a node of a kind nobody can reason about",
			break_: func(s *contract.Surface) { s.Nodes[0].Kind = "gate" },
			want:   `atc contract: CYYZ node "G12" has unknown kind "gate"`,
		},
		{
			// A node with no position cannot be taxied to.
			name:   "a node with no position at all",
			break_: func(s *contract.Surface) { s.Nodes[0].LatitudeDeg = math.NaN() },
			want:   `atc contract: CYYZ node G12 has a non-finite position`,
		},
		{
			name:   "a hold point on a runway the diagram does not contain",
			break_: func(s *contract.Surface) { s.Nodes[2].Runway = "05" },
			want:   `atc contract: CYYZ hold node "H15L" protects unknown runway "05"`,
		},
		{
			name:   "an edge leaving from nowhere",
			break_: func(s *contract.Surface) { s.Edges[0].From = "NOWHERE" },
			want:   `atc contract: CYYZ edge from unknown node "NOWHERE"`,
		},
		{
			name:   "an edge arriving at nowhere",
			break_: func(s *contract.Surface) { s.Edges[1].To = "NOWHERE" },
			want:   `atc contract: CYYZ edge to unknown node "NOWHERE"`,
		},
		{
			name:   "an edge that goes nowhere",
			break_: func(s *contract.Surface) { s.Edges[0].To = "G12" },
			want:   `atc contract: CYYZ edge "G12" leaves and arrives at the same node`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			diagram := aUsableDiagram()
			test.break_(&diagram)
			// The whole message, because the field and the node have to be
			// named.
			assert.EqualError(t, diagram.Validate(), test.want)
		})
	}
}

func TestAHoldPointNamedTheWayItIsSpokenStillProtectsItsRunway(t *testing.T) {
	// A hold on the approach end of 14/32 is "14", as a controller says it, and
	// is resolved against the pavement it belongs to.
	diagram := aUsableDiagram()
	diagram.Runways = []contract.Runway{
		{Ends: []contract.RunwayEnd{
			{Ident: "14", LatitudeDeg: 43.65, LongitudeDeg: -79.62},
			{Ident: "32", LatitudeDeg: 43.68, LongitudeDeg: -79.60},
		}},
	}
	diagram.Nodes[2].Runway = "RWY 14"
	require.NoError(t, diagram.Validate())

	diagram.Nodes[2].Runway = "32R"
	assert.ErrorContains(t, diagram.Validate(), "protects unknown runway")
}

// A hold with no expiry could never be given back if the console that took it
// died.
func TestARunwayHoldIsGivenToSomebodyForSomeTime(t *testing.T) {
	expiry := time.Now().Add(time.Minute)
	tests := []struct {
		name string
		hold contract.RunwayHold
		want string
	}{
		{"no field", contract.RunwayHold{Runway: "07/25", FlightID: "AC21", Until: expiry},
			"needs a facility"},
		{"no runway", contract.RunwayHold{Facility: "CYYZ", FlightID: "AC21", Until: expiry},
			`needs a runway, got ""`},
		{"a word that names no runway", contract.RunwayHold{Facility: "CYYZ", Runway: "the active", FlightID: "AC21", Until: expiry},
			`needs a runway, got "the active"`},
		{"nobody to give it to", contract.RunwayHold{Facility: "CYYZ", Runway: "07/25", Until: expiry},
			"needs a flight"},
		{"no expiry", contract.RunwayHold{Facility: "CYYZ", Runway: "07/25", FlightID: "AC21"},
			"needs an expiry"},
	}
	for _, test := range tests {
		hold := test.hold
		err := hold.Validate()
		require.Error(t, err, test.name)
		assert.ErrorContains(t, err, test.want)
	}

	whole := contract.RunwayHold{Facility: "CYYZ", Runway: "07/25", FlightID: "AC21", Until: expiry}
	require.NoError(t, whole.Validate())
}
