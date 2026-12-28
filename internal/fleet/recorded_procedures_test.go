package fleet

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// recordedFlight was recorded out of Toronto off 06L and into Chicago on 28C.
func recordedFlight() timetable.Flight {
	return timetable.Flight{Origin: "CYYZ", Destination: "KORD", DepartureRunway: "06L", ArrivalRunway: "28C",
		SID: "GOPUP4", STAR: "WYNDE2", Route: "GOPUP4 HOCKE DCT WYNDE WYNDE2"}
}

// Where the field is using the runway the flight was recorded on, the
// recorded procedure is filed and flown as it was.
func TestARecordedProcedureOffTheRunwayInUseIsKept(t *testing.T) {
	f := recordedFlight()
	assert.Equal(t, f, refitProcedures(f, endInUse{Runway: "06L", Known: true}, endInUse{Runway: "28C", Known: true}))
	assert.Equal(t, f, refitProcedures(f, endInUse{Runway: "6L", Known: true}, endInUse{Runway: "RW28C", Known: true}),
		"one runway however it is written")
}

// Where it is using another, the flight does not file the procedure, and the
// controllers choose one for the runway in use. An arrival files that runway.
func TestARecordedProcedureOffAnotherRunwayIsNotFiled(t *testing.T) {
	f := recordedFlight()

	got := refitProcedures(f, endInUse{Runway: "24R", Known: true}, endInUse{Runway: "28C", Known: true})
	assert.Equal(t, "", got.SID)
	assert.Equal(t, "", got.DepartureRunway)
	assert.Equal(t, "HOCKE DCT WYNDE WYNDE2", got.Route)
	assert.Equal(t, "WYNDE2", got.STAR, "the arrival end is its own question")

	got = refitProcedures(f, endInUse{Runway: "06L", Known: true}, endInUse{Runway: "10C", Known: true})
	assert.Equal(t, "GOPUP4", got.SID)
	assert.Equal(t, "", got.STAR)
	assert.Equal(t, "10C", got.ArrivalRunway)
	assert.Equal(t, "GOPUP4 HOCKE DCT WYNDE", got.Route)

	got = refitProcedures(f, endInUse{Runway: "24R", Known: true}, endInUse{Runway: "10C", Known: true})
	assert.Equal(t, "HOCKE DCT WYNDE", got.Route)

	got = refitProcedures(timetable.Flight{SID: "BOMET8", DepartureRunway: "07", Route: "BOMET8 DCT TALEB DCT KANIK"},
		endInUse{Runway: "25", Known: true}, endInUse{})
	assert.Equal(t, "TALEB DCT KANIK", got.Route, "no DCT left at either end")

	got = refitProcedures(timetable.Flight{SID: "BOMET8", Route: "BOMET8 TALEB"}, endInUse{Runway: "07", Known: true}, endInUse{})
	assert.Equal(t, "TALEB", got.Route, "a procedure recorded with no runway matches none")
}

// A departure published for the runway it is given now is filed with that runway. In
// kden/3 Denver gave EMMYS8 off 34L runway 35L, and the flight lost a departure
// published for both; the field picks between parallels by the way a SID turns.
func TestARecordedDepartureThatServesTheRunwayInUseIsKept(t *testing.T) {
	airport := navdata.Airport{ICAO: "KDEN", Procedures: []contract.Procedure{
		{Kind: contract.ProcedureSID, Ident: "EMMYS8", Runways: []string{"34L", "34R", "35L"}}}}
	f := timetable.Flight{Origin: "KDEN", SID: "EMMYS8", DepartureRunway: "34L", Route: "EMMYS8 ZIRKL DCT KANIK"}
	for given, want := range map[string]timetable.Flight{
		"35L": {Origin: "KDEN", SID: "EMMYS8", DepartureRunway: "35L", Route: "EMMYS8 ZIRKL DCT KANIK"},
		"08":  {Origin: "KDEN", Route: "ZIRKL DCT KANIK"},
	} {
		s := &spawner{log: slog.New(slog.DiscardHandler), data: published{dataset: oneField(t, &airport)},
			field: configurationFunc(func(contract.RunwayQuery) contract.RunwayInUse { return contract.RunwayInUse{Runway: given} })}
		got, _ := s.refit(t.Context(), f, "f1", geo.At(39.86, -104.67), true)
		assert.Equal(t, want, got, given)
	}
}

// oneFieldStore is a dataset of one airport.
type oneFieldStore struct {
	navdata.Store
	manifest navdata.Manifest
	chunks   map[string][]byte
}

func (s *oneFieldStore) Active(context.Context) (string, bool, error) {
	return s.manifest.DatasetID, true, nil
}
func (s *oneFieldStore) Manifest(context.Context, string) (navdata.Manifest, bool, error) {
	return s.manifest, true, nil
}

func (s *oneFieldStore) Chunk(_ context.Context, _ string, ref navdata.ChunkRef) ([]byte, bool, error) {
	body, found := s.chunks[ref.Key]
	return body, found, nil
}

func oneField(t *testing.T, airport *navdata.Airport) *navdata.Dataset {
	t.Helper()
	sources := []navdata.Fingerprint{{Kind: navdata.KindAirports, Label: "test"}}
	s := &oneFieldStore{chunks: map[string][]byte{}, manifest: navdata.Manifest{DatasetID: navdata.DatasetID(navdata.Cycle{}, sources),
		ParserVersion: navdata.ParserVersion, SchemaVersion: navdata.SchemaVersion, Sources: sources}}
	for key, value := range map[string]any{airport.ICAO: airport,
		"index": map[string]any{"airports": []navdata.AirportSummary{{ICAO: airport.ICAO}}}} {
		body, ref, err := navdata.EncodeChunk(navdata.KindAirports, key, value)
		require.NoError(t, err)
		s.chunks[key], s.manifest.Chunks = body, append(s.manifest.Chunks, ref)
	}
	dataset, err := navdata.Open(t.Context(), s)
	require.NoError(t, err)
	return dataset
}

// A field with no runway in use to give says nothing about the recording,
// and a flight caught aloft has flown its departure already: both stand.
func TestARecordingStandsWhereNothingSaysOtherwise(t *testing.T) {
	f := recordedFlight()
	assert.Equal(t, f, refitProcedures(f, endInUse{}, endInUse{}))
}

// configurationFunc answers a runway question from the query, as the field
// does.
type configurationFunc func(contract.RunwayQuery) contract.RunwayInUse

func (f configurationFunc) InUse(_ context.Context, _ string, q contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	return f(q), true, nil
}

// The spawner asks for the runway with the plan the flight files, as every
// controller does, so a field departing 05 and 06L keeps a departure recorded
// off 06L.
func TestTheRunwayIsAskedWithTheRecordedPlan(t *testing.T) {
	var asked []contract.RunwayQuery
	toronto := configurationFunc(func(q contract.RunwayQuery) contract.RunwayInUse {
		asked = append(asked, q)
		if q.Runway == "06L" {
			return contract.RunwayInUse{Runway: "06L"}
		}
		return contract.RunwayInUse{Runway: "05"}
	})
	s := &spawner{field: toronto}
	f := timetable.Flight{Origin: "CYYZ", Destination: "CYUL", SID: "GOPUP4", DepartureRunway: "06L",
		Route: "GOPUP4 HOCKE DCT WYNDE WYNDE2", STAR: "WYNDE2", ArrivalRunway: "24R"}

	departure := s.runwayFor(context.Background(), f.Origin, contract.RunwayDeparture, f, "f1", geo.At(43.68, -79.6))
	assert.Equal(t, endInUse{Runway: "06L", Known: true}, departure)
	require.NotEmpty(t, asked)
	assert.Equal(t, "GOPUP4", asked[0].Procedure)

	arrival := s.runwayFor(context.Background(), f.Destination, contract.RunwayArrival, f, "f1", geo.At(45, -74))
	assert.Equal(t, "24R", asked[1].Runway)
	assert.Equal(t, "WYNDE2", asked[1].Procedure)
	assert.Equal(t, endInUse{Runway: "05", Known: true}, arrival, "the field's answer, whatever was recorded")
}
