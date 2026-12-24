package answer

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Askable is a question a pilot can ask a seat by pressing a button
// (docs/architecture/pilot-menu.md): a fact on the seat's answer sheet, the
// button's label, and the words the press puts in the pilot's mouth. Which
// facts are askable, and how they are asked, is the seat's.
type Askable struct {
	Fact, Label, Ask string
}

// Questions are the question buttons a seat offers now: each askable whose
// fact the sheet holds, so a press is answered at once from the sheet with no
// model and no stand-by. "Say again" comes first where the seat has said
// something to repeat.
func Questions(sheet []Fact, askable []Askable, said bool, station, callsign string) []contract.MenuItem {
	var items []contract.MenuItem
	if said {
		items = append(items, contract.MenuItem{
			Key: contract.SayAgainKey, Label: "Say again",
			Sentence: station + ", " + callsign + ", say again",
		})
	}
	for _, question := range askable {
		if Holds(sheet, question.Fact) {
			items = append(items, contract.MenuItem{
				Key: contract.AskKey(question.Fact), Label: question.Label,
				Sentence: station + ", " + callsign + ", " + question.Ask,
			})
		}
	}
	return items
}

// Pressed is the answer to a question asked by button, said now: the last
// transmission again for "say again", in the language the pilot heard it in, or
// the fact asked for. False when it is not one, or the fact is no longer held,
// and the call is then answered as any other the position has no procedure for.
//
// The sheet and the role's words for the fact are asked for only once a button
// named one, because both look things up.
func (d *Desk) Pressed(ctx context.Context, exchanges contract.Exchanges, input contract.Input,
	sheet func() []Fact, report func(keys []string) contract.Words) (contract.Words, bool) {

	if input.Transcript.SayAgain() {
		return contract.LastSaidWords(ctx, exchanges, input.Flight.ID, d.Role)
	}
	fact, asked := input.Transcript.Asked()
	if !asked || !Holds(sheet(), fact) {
		return nil, false
	}
	said := report([]string{fact})
	if said == nil {
		return nil, false
	}
	return contract.Addressed(input.Flight.Callsign, said), true
}

// Holds reports whether the sheet holds a fact.
func Holds(sheet []Fact, key string) bool {
	for _, fact := range sheet {
		if fact.Key == key {
			return true
		}
	}
	return false
}
