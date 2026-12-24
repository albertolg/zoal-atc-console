package center

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The open tier waiting on another position (docs/architecture/lookups.md).
//
// "Is Ottawa expecting any holding?" is nothing Center holds and nothing a
// topic covers, so the open tier phones Ottawa Arrival and asks it in words.
// The conversation stops there: it is kept with the question, the call goes
// out as a coordination, and the reply — the facts Arrival chose from its own
// sheet, as values — carries the conversation on, on whichever activation it
// arrives. Forty-five seconds without a reply carries it on without one.

const (
	toolAsk = "ask_position"
	// toolDataref reads anything the simulator holds about the aircraft that
	// telemetry does not carry: the client reads any scalar dataref and
	// changes none.
	toolDataref = "read_dataref"
)

// datarefPath is what a dataref path looks like; anything else is refused
// before it reaches the aircraft.
var datarefPath = regexp.MustCompile(`^sim/[A-Za-z0-9_]+(/[A-Za-z0-9_\[\]]+){1,8}$`)

// datarefTool is the aircraft as an open tool.
func datarefTool() answer.Tool {
	return answer.Tool{Name: toolDataref, Async: true,
		Params: []answer.Param{{Name: "path", Detail: "an X-Plane dataref path, e.g. sim/cockpit2/autopilot/vvi_dial_fpm"}},
		// The paths it can count on are named: asked about fuel and landing
		// lights with none, the model guessed paths from memory that do not
		// exist, and a path that does not exist reads nothing.
		Detail: datarefDetail}
}

// askTool is the landline as an open tool, offered where there is somebody to
// phone.
func (m *Module) askTool(ctx context.Context, input contract.Input) (answer.Tool, bool) {
	_, name, found := m.arrivalDesk(ctx, input)
	if !found {
		return answer.Tool{}, false
	}
	return answer.Tool{Name: toolAsk, Async: true,
		Params: []answer.Param{
			{Name: "position", Values: []string{askArrival}, Detail: "who to phone"},
			{Name: "question", Detail: "the question, in a few plain words"},
		},
		Detail: "phone " + name + ", the approach position at the destination, and ask it one question about " +
			"the arrival there; it answers with the facts it holds",
	}, true
}

// openCall is what a waiting conversation's pending call becomes: a
// coordination to another position, or a query to the aircraft.
func (m *Module) openCall(ctx context.Context, rec *recorder, input contract.Input, open answer.OpenState) bool {
	pending := open.Pending
	if pending == nil {
		return false
	}
	if pending.Tool == toolDataref {
		path := strings.TrimSpace(pending.Args["path"])
		if !datarefPath.MatchString(path) {
			return false
		}
		rec.Queries = append(rec.Queries, contract.AircraftQuery{ID: pending.ID, Datarefs: []string{path}})
		return true
	}
	call, sent := m.askCall(ctx, input, open)
	if sent {
		rec.Coordination = append(rec.Coordination, call)
	}
	return sent
}

// askCall is the coordination an ask_position call becomes.
func (m *Module) askCall(ctx context.Context, input contract.Input, open answer.OpenState) (contract.CoordinationEffect, bool) {
	pending := open.Pending
	if pending.Tool != toolAsk {
		return contract.CoordinationEffect{}, false
	}
	station, _, reachable := m.arrivalDesk(ctx, input)
	if !reachable {
		return contract.CoordinationEffect{}, false
	}
	return contract.Inquire(contract.RoleCenter, station, contract.Inquiry{
		ID: pending.ID, Topic: contract.InquiryQuestion, Question: pending.Args["question"],
	}), true
}

// waitOn sends the pending call and keeps the conversation with the question.
// A call that cannot be sent is answered "no answer" at once.
func (m *Module) waitOn(ctx context.Context, rec *recorder, state State, input contract.Input,
	asked answer.Question, open answer.OpenState) (contract.Outcome, error) {
	if !m.openCall(ctx, rec, input, open) {
		resumed := questions.ResumeOpen(ctx, m.model, m.tools(ctx, state, input), open, "", false)
		return m.openStep(ctx, rec, state, input, asked, resumed)
	}
	return rec.Silent("center_open_waiting", questions.Wait(&rec.Recorder, input, open))
}

// openAnswered is the reply to the open tier's call.
func (m *Module) openAnswered(ctx context.Context, rec *recorder, state State, input contract.Input,
	reply contract.InquiryAnswer, open answer.OpenState) (contract.Outcome, error) {
	result := ""
	if reply.Known && len(reply.Facts) > 0 {
		result = strings.Join(reply.Facts, "; ")
	}
	resumed := questions.ResumeOpen(ctx, m.model, m.tools(ctx, state, input), open, result, result != "")
	return m.openStep(ctx, rec, state, input, *state.Asking, resumed)
}

// openStep is where the conversation went next: waiting on another call, or
// an answer prepared and said on the next activation.
func (m *Module) openStep(ctx context.Context, rec *recorder, state State, input contract.Input,
	asked answer.Question, found answer.OpenAnswer) (contract.Outcome, error) {
	if found.Waiting != nil {
		return m.waitOn(ctx, rec, state, input, asked, *found.Waiting)
	}
	wanted := ""
	if asked.Open != nil {
		wanted = asked.Open.Wanted
	}
	rec.Add(eventQuestionPrepared, m.openReply(input, asked, wanted, found))
	return rec.Silent("center_open_answered", questions.Resume(input))
}

// readingAnswered is the aircraft answering the open tier's query.
func (m *Module) readingAnswered(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	values, open, ours := questions.ReadingReplied(state.Asking, input)
	if !ours {
		return rec.Silent("center_reading_not_awaited")
	}
	paths := make([]string, 0, len(values))
	for path := range values {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	read := make([]string, 0, len(paths))
	for _, path := range paths {
		read = append(read, fmt.Sprintf("%s = %g", path, values[path]))
	}
	resumed := questions.ResumeOpen(ctx, m.model, m.tools(ctx, state, input), open, strings.Join(read, "; "), len(read) > 0)
	return m.openStep(ctx, rec, state, input, *state.Asking, resumed)
}

const datarefDetail = "read one X-Plane dataref from the aircraft, for anything about it the aircraft tool does not show. Only a single " +
	"number can be read, and a path that does not exist reads nothing. Known paths: " +
	"sim/flightmodel/weight/m_fuel_total (fuel on board, kg); sim/cockpit2/switches/landing_lights_on, " +
	"taxi_light_on, beacon_on, strobe_lights_on, navigation_lights_on (1 on, 0 off); " +
	"sim/cockpit2/controls/flap_ratio (0 up to 1 full); sim/cockpit2/controls/gear_handle_down (1 down); " +
	"sim/cockpit2/controls/parking_brake_ratio; sim/cockpit2/autopilot/autopilot_on; " +
	"sim/cockpit2/autopilot/vvi_dial_fpm, altitude_dial_ft, heading_dial_deg_mag_pilot, " +
	"airspeed_dial_kts_mach (the autopilot's selected values); sim/flightmodel/misc/machno (Mach)"
