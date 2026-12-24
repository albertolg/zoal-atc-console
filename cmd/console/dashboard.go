package main

import (
	_dashboard "github.com/x-z7a/zoal-atc-console/cmd/console/dashboard"
	"github.com/x-z7a/zoal-atc-console/internal/airline"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
	"github.com/x-z7a/zoal-atc-console/internal/web/middleware"
)

// serveDashboard mounts the read-only strip board of controller positions.
func (c *console) serveDashboard(data published, flights *flight.Flights, pictures *redisstore.SurveillancePictureStore, host *atcruntime.Host) error {
	// The dashboard shows every transcript, position and clearance the
	// facility can see. No credential is a choice the operator makes by
	// leaving it unset: the dashboard is then open to anyone who can reach
	// this address. Said once, loudly, rather than refused.
	if c.cfg.DashboardToken == "" && !loopbackOnly(c.cfg.Addr) {
		c.log.Warn("dashboard has no credential and is open to anyone who can reach it",
			"addr", c.cfg.Addr, "set", "-dashboard-token or ZOAL_ATC_DASHBOARD_TOKEN")
	}
	dash, err := dashboard.New(c.streams, pictures, dashboard.Config{
		Instance: c.cfg.Instance, Roles: host.Roles(), Tails: c.streams, Flights: flights,
		Conversations:   redisstore.NewConversationStore(c.redis, 0),
		Airports:        navdata.ControllerAirports(data.dataset),
		Areas:           &_dashboard.PublishedAreas{Dataset: data.dataset},
		Charts:          &_dashboard.PublishedChart{Dataset: data.dataset},
		Handoffs:        redisstore.NewCustodyStore(c.redis),
		Tuned:           &_dashboard.TunedStation{Directory: data.directory, Handoffs: redisstore.NewCustodyStore(c.redis)},
		Plans:           filedPlans(redisstore.NewFlightPlanStore(c.redis, 0)),
		Strips:          redisstore.NewStripStore(c.redis),
		Fixes:           navdata.ControllerFixes(data.dataset),
		Declination:     navdata.ControllerDeclination(data.dataset),
		Trails:          redisstore.NewTrailStore(c.redis, 0),
		ControllerPlans: redisstore.NewPlanStore(c.redis),
		Telephony:       airline.Designators(),
	})
	if err != nil {
		return err
	}
	c.web.Token = c.cfg.DashboardToken
	c.web.Dashboard = dash
	// A board left open is counted, every console sharing the counts, and a
	// client reading it faster than a person can is fed false data (#1183).
	c.web.Throttle = middleware.NewThrottle(redisstore.NewDashboardThrottleStore(c.redis),
		middleware.Limits{}, c.log)
	return nil
}
