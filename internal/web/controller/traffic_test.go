package controller_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/fleet"
	"github.com/x-z7a/zoal-atc-console/internal/web"
)

const aircraftPath = "/v1/traffic/ai/aircraft"

// aiFleet answers every request the same way and remembers what it was asked.
type aiFleet struct {
	queued bool
	err    error
	asked  []fleet.BoardRequest
	left   []string
}

func (f *aiFleet) Aircraft(context.Context) ([]string, error) {
	return []string{"ai:op:ACA451", "ai:op:WJA12"}, f.err
}

func (f *aiFleet) Board(_ context.Context, request fleet.BoardRequest) (fleet.Boarded, error) {
	f.asked = append(f.asked, request)
	if f.err != nil {
		return fleet.Boarded{}, f.err
	}
	boarded := fleet.Boarded{FlightID: "ai:op:" + request.Callsign, Queued: f.queued}
	if !f.queued {
		boarded.Aircraft = map[string]string{"stand": "12"}
	}
	return boarded, nil
}

func (f *aiFleet) Leave(_ context.Context, id string) (fleet.Left, error) {
	f.left = append(f.left, id)
	if f.err != nil {
		return fleet.Left{}, f.err
	}
	return fleet.Left{FlightID: id, Queued: f.queued}, nil
}

const boarding = `{"callsign":"aca451","airport":"cyow","destination":"cyyz"}`

// Done here is a different answer from put in line for the console that flies
// the fleet: a script told 201 looks for the aircraft at once.
func TestAnOperatorIsToldWhetherItIsDoneOrInLine(t *testing.T) {
	here := &aiFleet{}
	handler := web.New(web.Router{Fleet: here}, nil)
	boarded := request(t.Context(), handler, http.MethodPost, aircraftPath, boarding)
	assert.Equal(t, http.StatusCreated, boarded.Code)
	assert.JSONEq(t, `{"flight_id":"ai:op:ACA451","aircraft":{"stand":"12"}}`, boarded.Body.String())
	left := request(t.Context(), handler, http.MethodDelete, aircraftPath+"/ai:op:ACA451", "")
	assert.Equal(t, http.StatusNoContent, left.Code)
	assert.Empty(t, left.Body.String())
	assert.Equal(t, []string{"ai:op:ACA451"}, here.left)

	handler = web.New(web.Router{Fleet: &aiFleet{queued: true}}, nil)
	boarded = request(t.Context(), handler, http.MethodPost, aircraftPath, boarding)
	assert.Equal(t, http.StatusAccepted, boarded.Code)
	assert.JSONEq(t, `{"flight_id":"ai:op:ACA451","queued":"board"}`, boarded.Body.String())
	left = request(t.Context(), handler, http.MethodDelete, aircraftPath+"/ai:op:ACA451", "")
	assert.Equal(t, http.StatusAccepted, left.Code)
	assert.JSONEq(t, `{"flight_id":"ai:op:ACA451","queued":"leave"}`, left.Body.String())
}

// Each reason the fleet refuses is one an operator answers differently: fix
// the request, leave it, or try again.
func TestARefusalIsAnsweredByItsReason(t *testing.T) {
	cause := errors.New("it said no")
	for name, c := range map[string]struct {
		err  error
		want int
	}{
		"nowhere to put it":        {fleet.Refuse(fleet.Unplaceable, cause), http.StatusUnprocessableEntity},
		"another console's flight": {fleet.Refuse(fleet.Conflict, cause), http.StatusConflict},
		"not one of the fleet's":   {fleet.Refuse(fleet.NotFlown, cause), http.StatusNotFound},
		"shared state down":        {fleet.Refuse(fleet.Unavailable, cause), http.StatusServiceUnavailable},
		"a reason nobody gave":     {cause, http.StatusServiceUnavailable},
	} {
		handler := web.New(web.Router{Fleet: &aiFleet{err: c.err}}, nil)
		boarded := request(t.Context(), handler, http.MethodPost, aircraftPath, boarding)
		assert.Equal(t, c.want, boarded.Code, name)
		assert.Equal(t, "it said no\n", boarded.Body.String(), name)
		left := request(t.Context(), handler, http.MethodDelete, aircraftPath+"/ai:op:ACA451", "")
		assert.Equal(t, c.want, left.Code, name)
		assert.Equal(t, "it said no\n", left.Body.String(), name)
	}
}

func TestABoardRequestTheConsoleCannotReadNeverReachesTheFleet(t *testing.T) {
	for name, c := range map[string]struct{ body, says string }{
		"nothing":        {"", "body must be a JSON aircraft\n"},
		"not JSON":       {"ACA451", "body must be a JSON aircraft\n"},
		"a wrong kind":   {`{"callsign":451}`, "body must be a JSON aircraft\n"},
		"no destination": {`{"callsign":"ACA451","airport":"CYOW"}`, fleet.ErrBoardIncomplete.Error() + "\n"},
		"blank airport":  {`{"callsign":"ACA451","airport":" ","destination":"CYYZ"}`, fleet.ErrBoardIncomplete.Error() + "\n"},
		"a body without end": {`{"callsign":"ACA451","airport":"CYOW","destination":"CYYZ","stand":"` +
			strings.Repeat("9", 1<<16) + `"}`, "body must be a JSON aircraft\n"},
	} {
		flown := &aiFleet{}
		answer := request(t.Context(), web.New(web.Router{Fleet: flown}, nil), http.MethodPost, aircraftPath, c.body)
		assert.Equal(t, http.StatusBadRequest, answer.Code, name)
		assert.Equal(t, c.says, answer.Body.String(), name)
		assert.Empty(t, flown.asked, name)
	}
}

func TestTheFleetIsListedOrSaysWhyNot(t *testing.T) {
	listed := get(t, web.New(web.Router{Fleet: &aiFleet{}}, nil), aircraftPath)
	assert.Equal(t, http.StatusOK, listed.Code)
	assert.JSONEq(t, `{"aircraft":["ai:op:ACA451","ai:op:WJA12"]}`, listed.Body.String())

	down := get(t, web.New(web.Router{Fleet: &aiFleet{err: errDown}}, nil), aircraftPath)
	assert.Equal(t, http.StatusServiceUnavailable, down.Code)
	assert.Equal(t, "connection refused\n", down.Body.String())
}
