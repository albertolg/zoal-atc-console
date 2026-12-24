package fleet

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// Recorded out of Toronto off 06L and into Chicago on 28C.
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

// Where it is using another, the flight files neither the procedure nor the
// runway, as if it had filed none, and the controllers choose one for the
// runway in use.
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
	assert.Equal(t, "", got.ArrivalRunway)
	assert.Equal(t, "GOPUP4 HOCKE DCT WYNDE", got.Route)

	got = refitProcedures(f, endInUse{Runway: "24R", Known: true}, endInUse{Runway: "10C", Known: true})
	assert.Equal(t, "HOCKE DCT WYNDE", got.Route)

	got = refitProcedures(timetable.Flight{SID: "BOMET8", DepartureRunway: "07", Route: "BOMET8 DCT TALEB DCT KANIK"},
		endInUse{Runway: "25", Known: true}, endInUse{})
	assert.Equal(t, "TALEB DCT KANIK", got.Route, "no DCT left at either end")

	got = refitProcedures(timetable.Flight{SID: "BOMET8", Route: "BOMET8 TALEB"}, endInUse{Runway: "07", Known: true}, endInUse{})
	assert.Equal(t, "TALEB", got.Route, "a procedure recorded with no runway matches none")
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
// controller does, so a field using the recorded runway gives it: Toronto
// departing 05 and 06L keeps a departure recorded off 06L.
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
