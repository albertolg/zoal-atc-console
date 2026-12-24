package navdata

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ReadNavigraphLocalizers reads the export's ILS table: every localizer, with
// the runway end it serves, keyed by airport.
func ReadNavigraphLocalizers(ctx context.Context, path string) (map[string][]contract.Localizer, error) {
	db, err := openNavigraph(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(loc_airport_ident, ''), COALESCE(loc_runway_name, ''), COALESCE(ident, ''),
		       COALESCE(frequency, 0), COALESCE(loc_heading, -1), COALESCE(gs_pitch, 0), laty, lonx
		FROM ils ORDER BY ils_id`)
	if err != nil {
		return nil, fmt.Errorf("navdata: read localizers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]contract.Localizer{}
	for rows.Next() {
		var airport string
		var kHz int64
		var localizer contract.Localizer
		if err := rows.Scan(&airport, &localizer.Runway, &localizer.Ident, &kHz, &localizer.CourseTrueDeg,
			&localizer.GlideslopeDeg, &localizer.LatitudeDeg, &localizer.LongitudeDeg); err != nil {
			return nil, fmt.Errorf("navdata: read localizers: %w", err)
		}
		airport = strings.ToUpper(strings.TrimSpace(airport))
		localizer.Runway = contract.NormalizeRunway(localizer.Runway)
		localizer.Ident = strings.ToUpper(strings.TrimSpace(localizer.Ident))
		// A localizer is on 108–112 MHz, written in kilohertz; anything else
		// in the column is a GLS channel number, which is not a frequency.
		if kHz >= 108000 && kHz <= 112000 {
			localizer.FrequencyHz = contract.FrequencyHz(kHz * 1000)
		}
		if airport == "" || localizer.Runway == "" || localizer.CourseTrueDeg < 0 || localizer.CourseTrueDeg > 360 {
			continue
		}
		out[airport] = append(out[airport], localizer)
	}
	return out, rows.Err()
}
