package controller

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	webmodel "github.com/x-z7a/zoal-atc-console/internal/web/model"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// Operator answers what an operator or a scraper asks: whether work is piling
// up, what was refused, where one turn went, and whether this console is
// whole.
type Operator struct {
	Model *webmodel.Operator
}

// errUnreachable is what an operator is told when shared state does not
// answer.
var errUnreachable = errors.New("shared state is unreachable")

// Metrics is numbers about the console, read from shared state rather than
// tallied here. The stream names alone say which facilities this fleet is
// working.
func (o *Operator) Metrics(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	view.Metrics(c, o.Model.Metrics(ctx))
}

// DeadLetters is what the console refused, newest first: ?limit= per stream,
// up to model.MaxDeadLetters.
func (o *Operator) DeadLetters(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	limit, _ := strconv.ParseInt(c.Query("limit"), 10, 64)
	refused, err := o.Model.DeadLetters(ctx, limit)
	if err != nil {
		view.Text(c, http.StatusServiceUnavailable, errUnreachable.Error())
		return
	}
	view.JSON(c, http.StatusOK, refused)
}

// Trace is one turn, every hop it crossed, in order: ?id= is the turn or any
// event in it, and ?scan= how much of the journal to read.
func (o *Operator) Trace(c *gin.Context) {
	correlation := c.Query("id")
	if correlation == "" {
		view.Text(c, http.StatusBadRequest, "ask for a turn: /v1/trace?id=<turn or event id>")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	scan, _ := strconv.ParseInt(c.Query("scan"), 10, 64)
	trace, err := o.Model.Trace(ctx, correlation, scan)
	if err != nil {
		view.Text(c, http.StatusServiceUnavailable, errUnreachable.Error())
		return
	}
	view.JSON(c, http.StatusOK, trace)
}

// Health tells a load balancer whether to send this console pilots.
func (o *Operator) Health(c *gin.Context) {
	health := o.Model.Health()
	status := http.StatusOK
	if !health.Ready {
		status = http.StatusServiceUnavailable
	}
	view.JSON(c, status, health)
}

// Controllers names the controllers this console hosts.
func (o *Operator) Controllers(c *gin.Context) {
	view.JSON(c, http.StatusOK, o.Model.Controllers())
}
