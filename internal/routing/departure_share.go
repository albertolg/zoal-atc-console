package routing

import (
	"context"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// departureByLoad is the position a departure being handed over goes to: the one on the
// frequency its clearance named, or the quietest open one where that is far busier.
//
// O'Hare's published flows name one departure frequency for every runway, and publish
// three positions. The clearance names it before the aircraft has pushed back, when
// nobody can say how busy it will be, so in a simulated O'Hare it was held for 85% of
// the time and the other two never opened (#1574).
//
// The position on the cleared frequency is where the clearance sends the pilot, so it
// counts as working whether or not the staffing record has it open.
func (d *Directory) departureByLoad(ctx context.Context, facility string, query contract.SectorQuery,
	published []contract.StationView) (contract.StationView, bool, error) {
	at := slices.IndexFunc(published, func(station contract.StationView) bool { return station.FrequencyHz == query.Cleared })
	if at < 0 {
		return contract.StationView{}, false, nil
	}
	cleared := published[at]
	airport, found, err := d.fields.Airport(ctx, facility)
	if err != nil || !found || airport == nil {
		return cleared, true, err
	}
	return d.handedByLoad(ctx, query.Flight, *airport, d.staffed(ctx, facility, contract.RoleDeparture, published), cleared), true, nil
}
