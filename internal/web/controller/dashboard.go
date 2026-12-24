package controller

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// Dashboard serves the read-only strip board.
type Dashboard struct {
	Board *dashboard.Dashboard
}

// Root sends a browser opening the console to its board.
func (d *Dashboard) Root(c *gin.Context) {
	view.Redirect(c, http.StatusTemporaryRedirect, "/dashboard")
}

// Page is the board itself.
func (d *Dashboard) Page(c *gin.Context) { view.Board(c) }

// Asset is one of the board's files.
func (d *Dashboard) Asset(c *gin.Context) { view.Asset(c, c.Param("filepath")) }

// Snapshot is the whole picture at once, for a script.
func (d *Dashboard) Snapshot(c *gin.Context) {
	snapshot, err := d.Board.Snapshot(c.Request.Context(), dashboard.RecentFlowLimit)
	if err != nil {
		view.Failed(c, http.StatusServiceUnavailable, err)
		return
	}
	view.Fresh(c, snapshot)
}

// Events streams the event journal: a snapshot, then every entry after the
// one the browser last saw, and a new snapshot whenever a track moves.
func (d *Dashboard) Events(c *gin.Context) {
	ctx := c.Request.Context()
	initial, err := d.Board.Snapshot(ctx, dashboard.RecentFlowLimit)
	if err != nil {
		view.Failed(c, http.StatusServiceUnavailable, err)
		return
	}
	after := strings.TrimSpace(c.GetHeader("Last-Event-ID"))
	if after == "" {
		after = strings.TrimSpace(c.Query("after"))
	}
	if after == "" || after == "$" {
		after = dashboard.FollowFrom(initial)
	}
	stream := view.OpenStream(c)
	if err := stream.Event("", "snapshot", initial); err != nil {
		return
	}
	stream.Flush()

	for {
		records, err := d.Board.ReadFlow(ctx, after, 100, 10*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			stream.Fail(err)
			return
		}
		if len(records) == 0 {
			if err := stream.Heartbeat(); err != nil {
				return
			}
			stream.Flush()
			continue
		}
		for _, record := range records {
			if err := stream.Event(record.EntryID, "flow", record); err != nil {
				return
			}
			after = record.EntryID
		}
		if dashboard.MovesThePicture(records) {
			next, err := d.Board.Snapshot(ctx, 0)
			if err != nil {
				stream.Fail(err)
				return
			}
			if err := stream.Event("", "snapshot", next); err != nil {
				return
			}
		}
		stream.Flush()
	}
}

// Positions is the board's positions, for a script.
func (d *Dashboard) Positions(c *gin.Context) {
	positions, err := d.Board.Positions(c.Request.Context())
	if err != nil {
		view.Failed(c, http.StatusServiceUnavailable, err)
		return
	}
	view.Fresh(c, positions)
}

// PositionsStream pushes the board's positions to a browser as they change,
// rather than the browser asking for all of it every few seconds whether
// anything moved or not.
func (d *Dashboard) PositionsStream(c *gin.Context) {
	view.Watch(c, "positions",
		func(ctx context.Context) (any, error) { return d.Board.Positions(ctx) },
		// Compared without the clock, which changes every time.
		func(answer any) any {
			positions := answer.(dashboard.PositionsView)
			positions.GeneratedAt = time.Time{}
			return positions
		})
}

// Chart is what the map draws under the traffic in the box in view.
func (d *Dashboard) Chart(c *gin.Context) {
	number := func(name string) float64 {
		value, _ := strconv.ParseFloat(c.Query(name), 64)
		return value
	}
	zoom, _ := strconv.Atoi(c.Query("z"))
	chart, err := d.Board.Chart(c.Request.Context(), dashboard.Box{
		South: number("s"), West: number("w"), North: number("n"), East: number("e"), Zoom: zoom,
	})
	if err != nil {
		view.Failed(c, http.StatusServiceUnavailable, err)
		return
	}
	view.Fresh(c, chart)
}

// Route is one flight's route.
func (d *Dashboard) Route(c *gin.Context) {
	flightID, ok := flightOf(c)
	if !ok {
		return
	}
	route, err := d.Board.Route(c.Request.Context(), flightID)
	if err != nil {
		view.Failed(c, http.StatusServiceUnavailable, err)
		return
	}
	view.Fresh(c, route)
}

// RouteStream pushes one flight's route as it changes: a new vector, an
// arrival cleared, a runway changed with the wind, or the aircraft moving on.
func (d *Dashboard) RouteStream(c *gin.Context) {
	flightID, ok := flightOf(c)
	if !ok {
		return
	}
	view.Watch(c, "route",
		func(ctx context.Context) (any, error) { return d.Board.Route(ctx, flightID) }, nil)
}

func flightOf(c *gin.Context) (string, bool) {
	flightID := strings.TrimSpace(c.Param("flight"))
	if flightID == "" {
		view.Text(c, http.StatusBadRequest, "flight is required")
		return "", false
	}
	return flightID, true
}
