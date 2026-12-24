package answer

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Sentences are what a role says around a question when it has no fact to
// report, each for the aircraft it is said to, and how it makes a reply in the
// pilot's language (RepliedIn). Every word is the role's own.
type Sentences struct {
	SayAgain, StandBy, SayRequest func(callsign string) contract.Words

	Replied func(contract.Input, contract.Words, func(text string) Reply) Reply
}

// Place is what a transmission this seat understood and cannot place is told
// (Desk.Unplaceable), in the role's words, with the timer that brings the
// question back where the pilot was stood by. The role says it.
func (d *Desk) Place(rec *contract.Recorder, input contract.Input, sentences Sentences,
	offered func() int) (contract.TransmissionCategory, contract.Words, []contract.TimerChange) {

	callsign := input.Flight.Callsign
	standing, due := d.Unplaceable(rec, input, offered)
	switch standing {
	case InDoubt:
		// The transcriber looping, not a pilot asking: the words are in doubt.
		return contract.CategorySayAgain, sentences.SayAgain(callsign), nil
	case NothingToOffer:
		// Nothing to look through is nothing to wait for.
		return contract.CategoryAdvisory, sentences.SayRequest(callsign), nil
	default:
		return contract.CategoryAdvisory, sentences.StandBy(callsign), []contract.TimerChange{due}
	}
}

// Report is the reply to a question that is not somebody else's: reported,
// what the role says about the facts found, or the role asking for the pilot's
// request. Every way of not knowing asks for the request, a fact the role has
// no words for among them.
//
// It is advisory and never a readback. Everything reported is something the
// role already decided or read; none of it decides anything.
func (d *Desk) Report(sentences Sentences, input contract.Input, found Finding, reported contract.Words) Reply {
	callsign := input.Flight.Callsign
	if found.Answered() && reported != nil {
		return sentences.Replied(input, contract.Addressed(callsign, reported), func(text string) Reply {
			return d.Reporting(found.Reported(), text)
		})
	}
	reason := found.Reason
	if found.Answered() {
		reason = "no_phrasing_for_" + strings.Join(found.Reported(), "+")
	}
	return sentences.Replied(input, sentences.SayRequest(callsign), func(text string) Reply {
		return d.NotKnown(reason, text)
	})
}
