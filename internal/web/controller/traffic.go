package controller

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/fleet"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// Fleet is the operator's door to the aircraft this console flies itself
// (docs/architecture/traffic.md, "The AI flight"). Any console answers: the
// one flying the fleet does what is asked at once, and any other puts it in
// line for that one.
type Fleet interface {
	// Aircraft is every AI flight the fleet flies, sorted.
	Aircraft(ctx context.Context) ([]string, error)
	// Board puts one aircraft at a stand, or in the air.
	Board(ctx context.Context, request fleet.BoardRequest) (fleet.Boarded, error)
	// Leave takes a flight away; every position forgets it.
	Leave(ctx context.Context, flightID string) (fleet.Left, error)
}

// Traffic is the operator's door to the aircraft this console flies itself.
// Any console answers: the one flying the fleet does what is asked at once,
// and any other puts it in line for that one (202 Accepted).
//
//	GET    /v1/traffic/ai/aircraft          the AI flights the fleet flies
//	POST   /v1/traffic/ai/aircraft          {"callsign":"ACA451","icao_type":"BCS3","airport":"CYOW",
//	                                         "destination":"CYYZ","cruise_ft":23000,"stand":"12"}
//	DELETE /v1/traffic/ai/aircraft/:id      the flight leaves; every position forgets it
type Traffic struct {
	Fleet Fleet
}

// maxBoardRequest bounds a board request's body.
const maxBoardRequest = 4096

// List is every AI flight the fleet flies.
func (t *Traffic) List(c *gin.Context) {
	aircraft, err := t.Fleet.Aircraft(c.Request.Context())
	if err != nil {
		view.Text(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	view.JSON(c, http.StatusOK, map[string]any{"aircraft": aircraft})
}

// Board puts one aircraft at a stand, or in the air.
func (t *Traffic) Board(c *gin.Context) {
	var request fleet.BoardRequest
	if err := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, maxBoardRequest)).Decode(&request); err != nil {
		view.Text(c, http.StatusBadRequest, "body must be a JSON aircraft")
		return
	}
	if err := request.Normalize(); err != nil {
		view.Text(c, http.StatusBadRequest, err.Error())
		return
	}
	boarded, err := t.Fleet.Board(c.Request.Context(), request)
	if err != nil {
		view.Text(c, fleetStatus(err), err.Error())
		return
	}
	if boarded.Queued {
		view.JSON(c, http.StatusAccepted, map[string]any{"flight_id": boarded.FlightID, "queued": "board"})
		return
	}
	view.JSON(c, http.StatusCreated, map[string]any{"flight_id": boarded.FlightID, "aircraft": boarded.Aircraft})
}

// Leave takes a flight away.
func (t *Traffic) Leave(c *gin.Context) {
	left, err := t.Fleet.Leave(c.Request.Context(), c.Param("id"))
	if err != nil {
		view.Text(c, fleetStatus(err), err.Error())
		return
	}
	if left.Queued {
		view.JSON(c, http.StatusAccepted, map[string]any{"flight_id": left.FlightID, "queued": "leave"})
		return
	}
	view.Empty(c, http.StatusNoContent)
}

func fleetStatus(err error) int {
	switch fleet.FailureOf(err) {
	case fleet.Unplaceable:
		return http.StatusUnprocessableEntity
	case fleet.Conflict:
		return http.StatusConflict
	case fleet.NotFlown:
		return http.StatusNotFound
	default:
		return http.StatusServiceUnavailable
	}
}
