package contract_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestTheFiledProcedureIsTheRoutesFirstOrLastElement(t *testing.T) {
	route := "DCT GOPUP4.HOCKE HOCKE DCT WYNDE WYNDE2 DCT"
	assert.Equal(t, "GOPUP4", contract.FiledDeparture(route))
	assert.Equal(t, "WYNDE2", contract.FiledArrival(route))
	assert.Equal(t, "GOPUP4", contract.FiledDeparture("gopup4/06l hocke"))
	assert.Empty(t, contract.FiledDeparture(" DCT "))
	assert.Empty(t, contract.FiledArrival(""))
}

// A departure takes the plan's runway and SID at its origin, an arrival its
// runway and STAR at its destination, and neither anywhere else.
func TestAQueryIsAskedWithWhatWasFiledAtThatEnd(t *testing.T) {
	plan := contract.FlightPlan{Origin: "CYYZ", Destination: "CYUL", Route: "GOPUP4 HOCKE DCT WYNDE WYNDE2",
		DepartureRunway: "06L", ArrivalRunway: "24R"}

	departure := (&contract.RunwayQuery{Operation: contract.RunwayDeparture}).Filed(plan, "cyyz")
	assert.Equal(t, "06L", departure.Runway)
	assert.Equal(t, "GOPUP4", departure.Procedure)

	arrival := (&contract.RunwayQuery{Operation: contract.RunwayArrival}).Filed(plan, "CYUL")
	assert.Equal(t, "24R", arrival.Runway)
	assert.Equal(t, "WYNDE2", arrival.Procedure)

	elsewhere := (&contract.RunwayQuery{Operation: contract.RunwayArrival}).Filed(plan, "KBOS")
	assert.Empty(t, elsewhere.Runway, "another field's question is not answered with this one's runway")
	assert.Empty(t, elsewhere.Procedure)

	field := (&contract.RunwayQuery{}).Filed(plan, "CYYZ")
	assert.Equal(t, contract.RunwayQuery{}, field, "a question about the field is not an aircraft's")

	asked := (&contract.RunwayQuery{Operation: contract.RunwayDeparture, Procedure: "DEDKI5", Runway: "05"}).Filed(plan, "CYYZ")
	assert.Equal(t, "DEDKI5", asked.Procedure, "what the query already says stands")
	assert.Equal(t, "05", asked.Runway)

	unnamed := (&contract.RunwayQuery{Operation: contract.RunwayDeparture}).Filed(contract.FlightPlan{DepartureRunway: "06L"}, "CYYZ")
	assert.Equal(t, "06L", unnamed.Runway, "a plan naming no origin is taken at the field it is asked about")
}

func TestAPlanThatCannotBeReadLeavesTheQuery(t *testing.T) {
	query := contract.RunwayQuery{Operation: contract.RunwayDeparture, FlightID: "f"}
	failing := contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{}, false, errors.New("down")
	})
	assert.Equal(t, query, contract.FiledQuery(context.Background(), failing, "f", "CYYZ", query))
	assert.Equal(t, query, contract.FiledQuery(context.Background(), nil, "f", "CYYZ", query))
	filed := contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Origin: "CYYZ", DepartureRunway: "06L"}, true, nil
	})
	assert.Equal(t, "06L", contract.FiledQuery(context.Background(), filed, "f", "CYYZ", query).Runway)
}
