package dashboard

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// TunedStation answers the dashboard's "who is this pilot tuned to" with
// routing's own answer, so the board and the radio agree on who would hear a
// call.
type TunedStation struct {
	Directory *routing.Directory
	Handoffs  routing.Handoffs
}

func (t *TunedStation) Tuned(ctx context.Context, record flight.Record) (contract.StationView, bool, error) {
	return t.Directory.Calling(ctx, t.Handoffs, record.ID, record.AirportID, record.ActiveFrequencyHz, record.Ownship)
}
