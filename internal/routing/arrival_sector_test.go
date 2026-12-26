package routing_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// Toronto's four Arrival frequencies, all published as "TORONTO", and its
// corner posts: the names cannot split them, and the gates do.
type arrivals struct{ published }

var corners = map[string]geo.Point{
	"IMEBA": geo.At(43.677+1.0, -79.63+1.3), // northeast
	"LINNG": geo.At(43.677-0.9, -79.63+0.6), // southeast
	"NAKBO": geo.At(43.677-0.6, -79.63-1.5), // southwest
	"BOXUM": geo.At(43.677+1.0, -79.63-0.7), // northwest
}

func (*arrivals) Airport(_ context.Context, icao string) (*navdata.Airport, bool, error) {
	if strings.ToUpper(icao) != "CYYZ" {
		return nil, false, nil
	}
	star := func(ident, gate string) contract.Procedure {
		return contract.Procedure{Kind: contract.ProcedureSTAR, Ident: ident, Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Fix: gate, Path: "IF"}}},
		}}
	}
	var frequencies []navdata.Frequency
	for _, hz := range torontoArrivals {
		frequencies = append(frequencies, navdata.Frequency{Service: navdata.ServiceApproach, Name: "TORONTO", Hz: hz, Code: "1055"})
	}
	return &navdata.Airport{ICAO: "CYYZ", LatitudeDeg: 43.677, LongitudeDeg: -79.63, Frequencies: frequencies,
		Procedures: []contract.Procedure{
			star("IMEBA9", "IMEBA"), star("LINNG3", "LINNG"), star("NAKBO6", "NAKBO"), star("BOXUM7", "BOXUM"),
		}}, true, nil
}

var torontoArrivals = []contract.FrequencyHz{124475000, 125400000, 132800000, 134175000}

// Four Approach frequencies published as "APP", one of them spoken with a
// different place because of Navigraph's call name for it. The published labels
// are the same, so the spoken names are not a split and the gates decide.
func TestArrivalsAreSplitByGateWhenOnlyTheSpokenPlaceDiffers(t *testing.T) {
	ctx := context.Background()
	var stations []navdata.PublishedStation
	for i, hz := range torontoArrivals {
		name := "Toronto Arrival"
		if i == 1 {
			name = "Pearson Arrival"
		}
		stations = append(stations, navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleApproach, FrequencyHz: hz, Name: name})
	}
	d, err := routing.NewDirectory(&arrivals{dataset(stations...)}, routing.DirectoryConfig{})
	require.NoError(t, err)

	seen := map[contract.FrequencyHz]bool{}
	for gate, p := range corners {
		station, found, err := d.Working(ctx, contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleApproach, At: contract.AircraftState{LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg, AltitudeFtMSL: 10000}})
		require.NoError(t, err)
		require.True(t, found, "%s: the gate decides", gate)
		seen[station.FrequencyHz] = true
	}
	assert.Len(t, seen, 4, "four corners, four Arrival frequencies")
}

func (*arrivals) Fix(_ context.Context, ident string, _, _ float64) (navdata.Fix, bool, error) {
	p, ok := corners[ident]
	return navdata.Fix{Ident: ident, LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg}, ok, nil
}

// Airports is Toronto alone, near enough to every gate to be called from it.
func (*arrivals) Airports(context.Context) ([]navdata.AirportSummary, error) {
	return []navdata.AirportSummary{{ICAO: "CYYZ", LatitudeDeg: 43.677, LongitudeDeg: -79.63}}, nil
}

func (*arrivals) Manifest() navdata.Manifest { return navdata.Manifest{DatasetID: "test-dataset"} }

func TestAnArrivalIsHandedToTheSectorOfItsGate(t *testing.T) {
	ctx := context.Background()
	var stations []navdata.PublishedStation
	for _, hz := range []contract.FrequencyHz{124475000, 125400000, 132800000, 134175000} {
		stations = append(stations, navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleApproach, FrequencyHz: hz, Name: "Toronto Arrival"})
	}
	d, err := routing.NewDirectory(&arrivals{dataset(stations...)}, routing.DirectoryConfig{})
	require.NoError(t, err)

	working := func(gate string, onGround bool) (contract.StationView, bool) {
		p := corners[gate]
		station, found, err := d.Working(ctx, contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleApproach, At: contract.AircraftState{LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg, AltitudeFtMSL: 10000, OnGround: onGround}})
		require.NoError(t, err)
		return station, found
	}
	seen := map[contract.FrequencyHz]bool{}
	for gate := range corners {
		station, found := working(gate, false)
		require.True(t, found, "no model, and still an answer: the gate decides")
		seen[station.FrequencyHz] = true
		again, _ := working(gate, false)
		assert.Equal(t, station.FrequencyHz, again.FrequencyHz, "the same gate, the same position")
	}
	assert.Len(t, seen, 4, "four corners, four Arrival frequencies")

	_, found := working("IMEBA", true)
	assert.False(t, found, "an aircraft on the ground is not arriving over a gate")
	other, found, err := d.Working(ctx, contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleDeparture, At: contract.AircraftState{LatitudeDeg: 44.6, LongitudeDeg: -78.3}})
	require.NoError(t, err)
	assert.False(t, found, "only Approach is split by gate (%v)", other)
}

// unlabelled is Toronto on a dataset whose airport does not list its channels,
// so what the positions are called is all there is to compare.
type unlabelled struct{ arrivals }

func (u *unlabelled) Airport(ctx context.Context, icao string) (*navdata.Airport, bool, error) {
	airport, found, err := u.arrivals.Airport(ctx, icao)
	if found {
		airport.Frequencies = nil
	}
	return airport, found, err
}

func TestWithNoPublishedLabelsTheNamesSayWhetherTheGatesSplitIt(t *testing.T) {
	working := func(names ...string) bool {
		var stations []navdata.PublishedStation
		for i, name := range names {
			stations = append(stations, navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleApproach,
				FrequencyHz: torontoArrivals[i], Name: name})
		}
		d, err := routing.NewDirectory(&unlabelled{arrivals{dataset(stations...)}}, routing.DirectoryConfig{})
		require.NoError(t, err)
		gate := corners["LINNG"]
		_, found, err := d.Working(t.Context(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleApproach, At: contract.AircraftState{LatitudeDeg: gate.LatitudeDeg, LongitudeDeg: gate.LongitudeDeg, AltitudeFtMSL: 10000}})
		require.NoError(t, err)
		return found
	}
	assert.True(t, working("Toronto Arrival", "toronto arrival "), "one name: the gates are the split")
	assert.False(t, working("Arrival North", "Arrival South"), "two names: the names are, and the gates say nothing")
}
