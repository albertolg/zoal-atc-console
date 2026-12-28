package fleet

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// choiceField is fields each using one runway, that remembers which ends it
// was asked about.
type choiceField struct {
	inUse map[string]string
	err   error
	asked []contract.RunwayOperation
}

func (f *choiceField) InUse(_ context.Context, airport string, q contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	f.asked = append(f.asked, q.Operation)
	runway, known := f.inUse[airport]
	return contract.RunwayInUse{Runway: runway}, known, f.err
}

func choiceRefitting(field contract.Configuration) *spawner {
	return &spawner{field: field, log: slog.New(slog.DiscardHandler)}
}

var choiceAt = geo.At(43.68, -79.6)

// A departure at its stand has both ends still to come, so each is checked
// against the runway its own field is using.
func TestADepartureIsRefittedAtBothEnds(t *testing.T) {
	field := &choiceField{inUse: map[string]string{"CYYZ": "24R", "KORD": "10C"}}
	got, _ := choiceRefitting(field).refit(t.Context(), recordedFlight(), "f1", choiceAt, true)
	assert.Equal(t, timetable.Flight{Origin: "CYYZ", Destination: "KORD", ArrivalRunway: "10C", Route: "HOCKE DCT WYNDE"}, got)
	assert.Equal(t, []contract.RunwayOperation{contract.RunwayDeparture, contract.RunwayArrival}, field.asked)

	field = &choiceField{inUse: map[string]string{"CYYZ": "06L", "KORD": "28C"}}
	got, _ = choiceRefitting(field).refit(t.Context(), recordedFlight(), "f1", choiceAt, true)
	assert.Equal(t, recordedFlight(), got,
		"both fields are using the runways it was recorded on")
}

// A flight caught aloft has flown its departure, whatever its origin is using
// now, and only its arrival is asked about.
func TestAFlightCaughtAloftKeepsTheDepartureItHasFlown(t *testing.T) {
	field := &choiceField{inUse: map[string]string{"CYYZ": "24R", "KORD": "10C"}}
	got, _ := choiceRefitting(field).refit(t.Context(), recordedFlight(), "f1", choiceAt, false)
	assert.Equal(t, "GOPUP4", got.SID)
	assert.Equal(t, "06L", got.DepartureRunway)
	assert.Empty(t, got.STAR)
	assert.Equal(t, "GOPUP4 HOCKE DCT WYNDE", got.Route)
	assert.Equal(t, []contract.RunwayOperation{contract.RunwayArrival}, field.asked)
}

// A flight recorded with no procedure has nothing to refit, and no field is
// asked on its account.
func TestAFlightWithNoRecordedProcedureAsksNoField(t *testing.T) {
	field := &choiceField{inUse: map[string]string{"CYYZ": "24R", "KORD": "10C"}}
	f := timetable.Flight{Origin: "CYYZ", Destination: "KORD", DepartureRunway: "06L", Route: "HOCKE DCT WYNDE"}
	got, _ := choiceRefitting(field).refit(t.Context(), f, "f1", choiceAt, true)
	assert.Equal(t, f, got)
	assert.Empty(t, field.asked)
}

// A field with no runway to give says nothing about the recording, so the
// recording stands: dropping it would leave the aircraft with no procedure at
// all.
func TestARecordingStandsWhereTheFieldHasNoRunwayToGive(t *testing.T) {
	f := recordedFlight()
	for name, field := range map[string]contract.Configuration{
		"no field to ask":           nil,
		"the field is not known":    &choiceField{},
		"the field names no runway": &choiceField{inUse: map[string]string{"CYYZ": "", "KORD": ""}},
		"the field cannot be reached": &choiceField{inUse: map[string]string{"CYYZ": "24R", "KORD": "10C"},
			err: errors.New("redis down")},
	} {
		got, _ := choiceRefitting(field).refit(t.Context(), f, "f1", choiceAt, true)
		assert.Equal(t, f, got, name)
	}

	nowhere := f
	nowhere.Destination = " "
	field := &choiceField{inUse: map[string]string{"CYYZ": "06L", " ": "10C"}}
	got, _ := choiceRefitting(field).refit(t.Context(), nowhere, "f1", choiceAt, true)
	assert.Equal(t, nowhere, got, "no destination to ask about")
}

// Taking an arrival off a route takes the DCT before it too: a route ending
// in DCT goes direct to nothing.
func TestNoDirectIsLeftAtTheEndOfARefittedRoute(t *testing.T) {
	got := refitProcedures(timetable.Flight{STAR: "WYNDE2", ArrivalRunway: "28C", Route: "HOCKE DCT WYNDE DCT WYNDE2"},
		endInUse{}, endInUse{Runway: "10C", Known: true})
	assert.Equal(t, "HOCKE DCT WYNDE", got.Route)
}
