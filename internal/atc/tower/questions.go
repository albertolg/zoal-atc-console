package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Questions a pilot can ask Tower by pressing a button
// (docs/architecture/pilot-menu.md): facts on this position's own answer
// sheet, each asked in the pilot's words. A press is answered at once from the
// same lookup the answer desk uses, with no model and no stand-by, because the
// pilot named the fact. Only a fact the sheet holds now is offered.
var askable = []answer.Askable{
	{Fact: factRunwayInUse, Label: "Runway?", Ask: "confirm runway in use"},
	{Fact: factSurfaceWind, Label: "Wind?", Ask: "request wind check"},
	{Fact: factDepartureFreq, Label: "Departure freq?", Ask: "say departure frequency"},
	{Fact: factGroundFrequency, Label: "Ground freq?", Ask: "say ground frequency"},
}

// questionItems are the questions offered now, and "say again" where this
// position has said something to repeat.
func (m *Module) questionItems(ctx context.Context, state State, input contract.Input, station, callsign string) []contract.MenuItem {
	_, said := contract.LastSaid(ctx, m.exchanges, input.Flight.ID, contract.RoleTower)
	return answer.Questions(m.sheet(ctx, state, input), askable, said, station, callsign)
}

// pressedQuestion is the answer to a question asked by button, said now
// (answer.Desk.Pressed): a readback still owed is still owed afterwards.
func (m *Module) pressedQuestion(ctx context.Context, state State, input contract.Input) (contract.Words, bool) {
	return questions.Pressed(ctx, m.exchanges, input,
		func() []answer.Fact { return m.sheet(ctx, state, input) },
		func(keys []string) contract.Words { return m.report(ctx, state, input, keys) })
}
