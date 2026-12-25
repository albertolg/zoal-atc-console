// Package panel answers the in-sim panel drawn by the shipped client.
//
// Alongside telemetry and audio, the aircraft's socket carries a numbered
// request/response protocol for the panel a pilot has open in the cockpit. This
// package is the console's side of it.
//
// It decides nothing and is not a controller. Everything it answers is either a
// projection another component wrote (what was said, what was filed) or a
// pilot's words entering where a transcript enters. No action may reach a
// controller by skipping the per-flight ordinal and the frequency gate, or
// typed and spoken turns would be answered out of order.
//
// The gateway attributes a request to the socket it arrived on, never to
// anything in the payload, so nothing here checks that a panel is asking about
// its own aircraft.
package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
)

// The actions the panel sends. This list is a wire contract with the shipped
// client's page, which keeps the same list in
// gui/zoal-atc/src/bridge/actions.ts. A rename on either side fails silently,
// so compare the two when changing one.
const (
	ActionSubmitText        = "submit_text"
	ActionCommLog           = "comm_log"
	ActionFlightPlan        = "flight_plan"
	ActionRefreshFlightPlan = "refresh_flight_plan"
	// ActionEndFlightSession is the pilot saying the journey is over. The panel
	// publishes that one fact, and each role working the flight decides what it
	// forgets.
	ActionEndFlightSession = "end_flight_session"
	// ActionSubscribe is not one of the actions the page can name. The panel
	// asks for everything at once in a frame of its own, and the gateway gives
	// it this name.
	ActionSubscribe = "subscribe"
)

// Answered is every action this console serves. The rest of the panel's list
// (the flight snapshot, the traffic, the facility bay, the status and the debug
// tail) is not built, and is refused by name so that the pilot can tell a
// refusal from a console that is not there.
//
// The panel's own preferences are deliberately absent. A pilot's SimBrief ID
// and notification settings belong to the pilot, not to the facility they are
// talking to, so the plugin keeps them and answers those actions locally, which
// also works while this console is unreachable. The plugin likewise answers
// tune_radio by writing the COM dataref itself.
func Answered() []string {
	return []string{
		ActionSubmitText, ActionCommLog, ActionFlightPlan,
		ActionRefreshFlightPlan, ActionEndFlightSession, ActionPilotCall, ActionPilotMenu,
	}
}

// Flights is the projected picture of a flight.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
}

// commLogArgs is what the panel may ask for. A limit it names is honoured up to
// the record's own depth, to keep unwanted lines off a socket the sim shares.
type commLogArgs struct {
	Limit int `json:"limit"`
}

type submitTextArgs struct {
	pilotRadioArgs
	Text string `json:"text"`
}

type refreshArgs struct {
	PilotID string `json:"pilotId"`
}

// planView is the flight plan as the panel renders it. The names are the page's
// own, from its FlightPlanView; a mismatch shows a blank tab without any error.
type planView struct {
	HasPlan      bool    `json:"hasPlan"`
	Callsign     string  `json:"callsign,omitempty"`
	Origin       string  `json:"origin,omitempty"`
	Destination  string  `json:"destination,omitempty"`
	CruiseAltFt  float64 `json:"cruiseAltFt,omitempty"`
	AircraftICAO string  `json:"aircraftIcao,omitempty"`
	Route        string  `json:"route,omitempty"`
	FirstFix     string  `json:"firstFix,omitempty"`
	ImportedAt   string  `json:"importedAt,omitempty"`
}

func viewOf(plan flightplan.Plan, found bool) planView {
	if !found {
		return planView{}
	}
	return planView{
		HasPlan: true, Callsign: plan.Callsign, Origin: plan.Origin, Destination: plan.Destination,
		CruiseAltFt: plan.CruiseAltFt, AircraftICAO: plan.AircraftICAO,
		Route: plan.Route, FirstFix: plan.FirstFix(),
		ImportedAt: plan.FiledAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
	}
}

func decode(payload json.RawMessage, into any) error {
	if len(payload) == 0 || string(payload) == "null" {
		return nil
	}
	if err := json.Unmarshal(payload, into); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	return nil
}

// refusal is what a pilot is told when an action cannot be served. It names the
// action so that the pilot can report which one failed.
func refusal(action string) string {
	return fmt.Sprintf("this console does not answer %q yet; it answers %s",
		action, strings.Join(Answered(), ", "))
}

// MaxTypedTurn bounds one typed transmission: roughly the characters in thirty
// seconds of speech, which is where the shipped client caps a spoken turn.
const MaxTypedTurn = 700
