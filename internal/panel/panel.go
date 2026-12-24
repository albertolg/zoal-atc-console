// Package panel answers the in-sim panel the shipped client already draws.
//
// The plugin has two halves and the console had only been terminating one of
// them. Alongside telemetry and audio, the same socket carries a numbered
// request/response protocol for the panel a pilot has open in the cockpit; this
// package is the console's side of it.
//
// It decides nothing and it is not a controller. Everything it answers is
// either a projection somebody else wrote — what was said, what was filed — or
// a pilot's words entering the system exactly where a transcript enters it.
// What it must never become is a second way to reach a controller: an action
// that skipped the per-flight ordinal and the frequency gate would mean the
// pilot who types and the pilot who speaks are two different systems sharing a
// radio, and the console would answer them out of order.
//
// A request is attributed to the socket it arrived on, never to anything the
// page could write into a payload. That is the gateway's doing rather than this
// package's, and it is why nothing here checks that a panel is asking about its
// own aircraft: it cannot ask about another one.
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
// client's page, which keeps the same list in gui/zoal-atc/src/bridge/actions.ts
// — a rename on either side fails closed and silently, so the two are meant to
// be diffed by eye rather than trusted to agree.
const (
	ActionSubmitText        = "submit_text"
	ActionCommLog           = "comm_log"
	ActionFlightPlan        = "flight_plan"
	ActionRefreshFlightPlan = "refresh_flight_plan"
	// ActionEndFlightSession is the pilot saying the journey is over.
	//
	// It decides nothing here either. The panel publishes one fact about the
	// flight and the roles working it retire whatever they remember; what a
	// controller keeps and what it throws away is the controller's own answer,
	// as it is for everything else that reaches one.
	ActionEndFlightSession = "end_flight_session"
	// ActionSubscribe is not one of the actions the page can name. The panel
	// asks for everything at once in a frame of its own, and the gateway gives
	// it this name so there is one shape below that point.
	ActionSubscribe = "subscribe"
)

// Answered is every action this console serves. The rest of the panel's list —
// the flight snapshot, the traffic, the facility bay, the status and the debug
// tail — are projections of state this console holds and have not been built.
// They are refused by name rather than ignored: a pilot looking at a blank tab
// cannot tell a console that will not answer from one that is not there, and
// the two call for different things to be done about it.
//
// The panel's own preferences are deliberately not on this list and never will
// be. A pilot's SimBrief ID and how they want to be notified belong to the
// person at the keyboard, not to whichever facility they happen to be talking
// to, and the plugin's config file already holds the SimBrief ID and already
// sends it on the hello. A copy here would be a second answer to a question
// that has one, and the two would drift the first time a pilot flew somewhere
// else. The plugin answers those two actions locally, which also means they
// keep working while this console is unreachable — which is when a pilot most
// needs to fix a setting. The pilot's radio is the same: the plugin answers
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
// the record's own depth, because a page that wants twenty lines should not be
// sent two hundred and fifty over a socket the sim is sharing.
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
// own, from its FlightPlanView; a mismatch here shows a blank tab rather than
// failing anything, which is the kind of break nobody notices.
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
// action, because a panel showing one blank tab and one working tab is easier
// to report than "the console is broken".
func refusal(action string) string {
	return fmt.Sprintf("this console does not answer %q yet; it answers %s",
		action, strings.Join(Answered(), ", "))
}

// MaxTypedTurn bounds one typed transmission. Thirty seconds of speech is
// roughly this many characters, and the shipped client caps a spoken turn at
// thirty seconds, so the two roads into this console are the same length.
const MaxTypedTurn = 700
