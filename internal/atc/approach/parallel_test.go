package approach_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// parallelTo08R is a runway parallel to 08R, some miles to the left of it as an arrival
// sees it, or to the right where that is negative.
func parallelTo08R(ident string, leftNM float64) contract.Runway {
	moved := func(end contract.RunwayEnd, ident string) contract.RunwayEnd {
		course := trueCourse08R * math.Pi / 180
		end.Ident = ident
		end.LatitudeDeg += math.Sin(course) * leftNM / 60
		end.LongitudeDeg -= math.Cos(course) * leftNM / (60 * math.Cos(threshold08R.LatitudeDeg*math.Pi/180))
		return end
	}
	return contract.Runway{Ends: []contract.RunwayEnd{moved(threshold08R, ident), moved(farEnd(), "far of "+ident)}}
}

// At a simulated O'Hare arrivals to 27R, 27C and 28C were all vectored at 4,000 feet,
// and the streams crossed at it. Turning on to parallels, aircraft are a thousand feet
// apart until established (7110.65 5-9-7).
func TestEveryOtherParallelBeingLandedOnIsJoinedAThousandFeetHigher(t *testing.T) {
	left, right, second := parallelTo08R("08L", 1), parallelTo08R("09", -1), parallelTo08R("07", 2)
	for name, field := range map[string]struct {
		runways []contract.Runway
		landing []string
		joined  int
	}{
		"only 08R is landed on":        {[]contract.Runway{left}, []string{"08R"}, 3000},
		"another to the left":          {[]contract.Runway{left}, []string{"08R", "08L"}, 4000},
		"another to the right":         {[]contract.Runway{right}, []string{"08R", "09"}, 3000},
		"two more to the left":         {[]contract.Runway{left, second}, []string{"07", "08L", "08R"}, 3000},
		"no configuration is authored": {[]contract.Runway{left}, nil, 3000},
	} {
		t.Run(name, func(t *testing.T) {
			deps := at08R(requestingTheILS(), usField(ils08R), threshold08R)
			deps.Surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
				return contract.Surface{AirportID: "CYOW", Runways: append([]contract.Runway{
					{Ends: []contract.RunwayEnd{threshold08R, farEnd()}}}, field.runways...)}, true, nil
			})
			deps.Field = contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
				return contract.RunwayInUse{Runway: "08R", Arrivals: field.landing}, true, nil
			})
			h := placedAndCheckedIn(t, deps, relativeTo(5, 7, trueCourse08R+180, 7000))
			// The descent is given with the identification.
			assigned := approachState(t, h).Assigned
			require.NotNil(t, assigned)
			assert.Equal(t, field.joined, assigned.AltitudeFt)
		})
	}
}
