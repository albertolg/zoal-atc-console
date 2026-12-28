package center

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What a call nobody heard had in it beside a level, an arrival or a direct of this
// position's own: that the aircraft is identified, and the answer to what its pilot
// asked for. Neither comes up again by itself. An identified aircraft calling again is
// not told "radar contact", and a pilot waiting for a direct would have to ask twice.
// So both are kept until they are known to have been heard.

// contactSaid is the call that said "radar contact", until it has been heard.
type contactSaid struct {
	ID      string `json:"id"`
	Station string `json:"station"`
	Unheard bool   `json:"unheard,omitempty"`
}

// routeAsked is a pilot's request for a direct or a deviation, until the call that
// answered it has been heard.
type routeAsked struct {
	ID      string         `json:"id"`
	Station string         `json:"station"`
	Intent  intent         `json:"intent"`
	Slots   contract.Slots `json:"slots,omitempty"`
	Unheard bool           `json:"unheard,omitempty"`
}

// answerUnheard records that a call was heard or not, for what it had in it.
func answerUnheard(rec *recorder, state State, result contract.DeliveryResult) {
	if state.Contact != nil && state.Contact.ID == result.TransmissionID ||
		state.RouteAsked != nil && state.RouteAsked.ID == result.TransmissionID {
		rec.Add(eventAnswerSettled, answerSettled{ID: result.TransmissionID, Heard: result.Delivered,
			SaidAgain: !result.Delivered && state.saidAgain(result.TransmissionID)})
	}
}

type answerSettled struct {
	ID    string `json:"id"`
	Heard bool   `json:"heard"`
	// SaidAgain is a call whose instruction has been said again since. "Radar contact"
	// is not in what is said again.
	SaidAgain bool `json:"saidAgain,omitempty"`
}

func (s *State) answerSettled(settled answerSettled) {
	if s.Contact != nil && s.Contact.ID == settled.ID {
		s.Contact = &contactSaid{ID: settled.ID, Station: s.Contact.Station, Unheard: true}
		if settled.Heard {
			s.Contact = nil
		}
	}
	if s.RouteAsked != nil && s.RouteAsked.ID == settled.ID {
		asked := *s.RouteAsked
		asked.Unheard = true
		s.RouteAsked = &asked
		if settled.Heard || settled.SaidAgain {
			s.RouteAsked = nil
		}
	}
}

// routeAnswered ends a request another call has answered since.
func (s *State) routeAnswered(id string) {
	if s.RouteAsked != nil && s.RouteAsked.ID != id {
		s.RouteAsked = nil
	}
}

// answerRoute answers a pilot asking for a direct or a deviation, and keeps what they
// asked for.
func (m *Module) answerRoute(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	if state.IdentifiedBy == input.Station.ID {
		asked := routeAsked{ID: input.TransmissionID(), Station: input.Station.ID, Intent: judged.Intent, Slots: judged.Slots}
		if input.Transcript != nil && judged.Intent != intentWeatherDeviation {
			if spelled := spelledFix(input.Transcript.Text); spelled != "" {
				asked.Slots = contract.Slots{"fix": spelled}
			}
		}
		rec.Add(eventRouteAsked, asked)
	}
	if judged.Intent == intentWeatherDeviation {
		return m.deviation(ctx, rec, state, input, judged)
	}
	return m.direct(ctx, rec, state, input, judged)
}

// answerAgain gives an aircraft what it never heard: that it is identified, and then
// what its pilot asked for, worked out from where the aircraft is now. The route waits
// for an alert to be over and its level read back.
func (m *Module) answerAgain(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.IdentifiedBy != input.Station.ID || state.handedOnBy(input.Station.ID) {
		return contract.Outcome{}, false, nil
	}
	if contact := state.Contact; contact != nil && contact.Unheard && contact.Station == input.Station.ID {
		rec.Add(eventRadarContact, radarContact{Station: input.Station.ID, ID: input.TransmissionID()})
		outcome, err := rec.instruct(input, contract.CategoryAdvisory,
			radarContactWords(input.Flight.Callsign, input.Station.Standard()), contract.Identified())
		return outcome, true, err
	}
	asked := state.RouteAsked
	if asked == nil || !asked.Unheard || asked.Station != input.Station.ID || state.Emergency != nil ||
		len(state.AlertedTracks) > 0 || state.TerrainAlert != nil || state.Assigned != nil && !state.Assigned.ReadBack {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.answerRoute(ctx, rec, state, input, judgement{Intent: asked.Intent, Slots: asked.Slots})
	return outcome, true, err
}
