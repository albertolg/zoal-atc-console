package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Questions a pilot can ask Delivery by pressing a button
// (docs/architecture/pilot-menu.md). Each names a fact on this position's
// answer sheet, so it is answered at once with no model and no stand-by. Only a
// fact the sheet holds now is offered.
var askable = []answer.Askable{
	{Fact: factSquawk, Label: "Squawk?", Ask: "confirm squawk"},
	{Fact: factClearedAltitude, Label: "Altitude?", Ask: "confirm cleared altitude"},
	{Fact: factDepartureFrequency, Label: "Departure freq?", Ask: "say departure frequency"},
	{Fact: factInformationLetter, Label: "ATIS?", Ask: "say current information"},
	{Fact: factAltimeter, Label: "Altimeter?", Ask: "request altimeter"},
	{Fact: factGroundFrequency, Label: "Ground freq?", Ask: "say ground frequency"},
}

// questionItems are the questions offered now, and "say again" where this
// position has said something to repeat.
func (m *Module) questionItems(ctx context.Context, state State, input contract.Input, filed contract.FlightPlan, station, callsign string) []contract.MenuItem {
	_, said := contract.LastSaid(ctx, m.exchanges, input.Flight.ID, contract.RoleDelivery)
	return answer.Questions(m.sheet(ctx, state, input, filed), askable, said, station, callsign)
}

// pressedQuestion is the answer to a question asked by button
// (answer.Desk.Pressed). It leaves a readback still owed in place.
func (m *Module) pressedQuestion(ctx context.Context, state State, input contract.Input, filed contract.FlightPlan) (contract.Words, bool) {
	return questions.Pressed(ctx, m.exchanges, input,
		func() []answer.Fact { return m.sheet(ctx, state, input, filed) },
		func(keys []string) contract.Words { return m.report(ctx, state, input, filed, keys) })
}
