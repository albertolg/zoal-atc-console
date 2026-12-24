package dashboard

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
)

// PublishedAreas answers the dashboard's question of where a position's
// airspace is from the dataset's own volumes: a centre's boundary from
// atc.dat, a terminal area from the airspace file, a tower's zone.
type PublishedAreas struct {
	Dataset *navdata.Dataset
}

// maxAreaVolumes bounds what one position sends to a browser: a centre can
// publish dozens of stacked volumes.
const maxAreaVolumes = 32

func (a *PublishedAreas) Area(ctx context.Context, facility string, role contract.Role) ([]dashboard.AreaVolume, error) {
	nav, err := a.Dataset.Navigation(ctx)
	if err != nil {
		return nil, err
	}
	terminal := role == contract.RoleApproach || role == contract.RoleDeparture
	seen := map[string]bool{}
	var out []dashboard.AreaVolume
	for _, published := range nav.Facilities {
		if !strings.EqualFold(published.FacilityID, facility) && !strings.EqualFold(published.ICAO, facility) {
			continue
		}
		same := published.Role == role ||
			(terminal && (published.Role == contract.RoleApproach || published.Role == contract.RoleDeparture))
		if !same {
			continue
		}
		for _, volume := range published.Airspace {
			if len(volume.Points) < 3 {
				continue
			}
			first := volume.Points[0]
			// The same volume published for two positions is one volume.
			key := fmt.Sprintf("%.4f|%.4f|%d|%.0f|%.0f", first.LatitudeDeg, first.LongitudeDeg,
				len(volume.Points), volume.FloorFt, volume.CeilingFt)
			if seen[key] {
				continue
			}
			seen[key] = true
			points := make([][2]float64, 0, len(volume.Points))
			for _, point := range volume.Points {
				points = append(points, [2]float64{point.LatitudeDeg, point.LongitudeDeg})
			}
			out = append(out, dashboard.AreaVolume{FloorFt: volume.FloorFt, CeilingFt: volume.CeilingFt, Points: points})
			if len(out) >= maxAreaVolumes {
				return out, nil
			}
		}
	}
	return out, nil
}
