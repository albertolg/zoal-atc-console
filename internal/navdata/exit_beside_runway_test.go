package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// besideRunway is Northwest Arkansas's 16L/34R and 16R/34L turned to lie west to east:
// 09R/27L is 180 m south of 09L/27R, their hold lines are 22 m apart, and taxiway B
// leaves 09L/27R on both sides at one place.
const besideRunway = `I
1200 Generated

1 1000 0 0 CTST Close Parallels
100 45.72 1 0 0.25 0 3 0  09L 45.0000 -75.0200 0 0 3 0 0 0 27R 45.0000 -74.9800 0 0 3 0 0 0
100 36.58 1 0 0.25 0 3 0  09R 44.99838 -75.0200 0 0 3 0 0 0 27L 44.99838 -74.9800 0 0 3 0 0 0
1200
1201 45.00081 -75.0000 both 1 one
1201 45.0000 -75.0000 both 2 two
1201 44.99928 -75.0000 both 3 three
1201 44.99908 -75.0000 both 4 four
1201 44.99838 -75.0000 both 5 five
1201 45.0030 -75.0000 both 6 six
1201 44.9960 -75.0000 both 7 seven
1201 45.0000 -75.0200 both 8 eight
1201 45.0000 -74.9800 both 9 nine
1202 3 4 twoway taxiway_E B
1202 2 3 twoway taxiway_E B
1204 departure 09L,27R
1204 arrival 09L,27R
1202 4 5 twoway taxiway_E B
1204 departure 09R,27L
1204 arrival 09R,27L
1202 5 7 twoway taxiway_E B
1204 departure 09R,27L
1204 arrival 09R,27L
1202 8 2 twoway runway 09L/27R
1202 2 9 twoway runway 09L/27R
`

// clearSide is the taxiway on the side of 09L/27R with no other runway.
const clearSide = `1202 1 2 twoway taxiway_E B
1204 departure 09L,27R
1204 arrival 09L,27R
1202 6 1 twoway taxiway_E B
`

// ENY3453 and SKW5434 landed on 16L there and turned off toward 16R, though the same
// taxiway leaves on the other side, to the terminal. They were on 16R before anybody had
// spoken to them (kord/23).
func TestAnArrivalTurnsOffAwayFromACloseParallel(t *testing.T) {
	places := navdata.NewPlaces(&oneField{parseField(t, besideRunway+clearSide+"99\n")})
	exit := places.Exit("CTST", "27R", motion.At(45, -74.9940), 270, motion.Size{})
	require.NotEmpty(t, exit)
	assert.Greater(t, exit[len(exit)-1].LatitudeDeg, 45.0008)
}

func TestAnArrivalWithNoOtherWayOffStopsShortOfTheParallel(t *testing.T) {
	places := navdata.NewPlaces(&oneField{parseField(t, besideRunway+"99\n")})
	exit := places.Exit("CTST", "27R", motion.At(45, -74.9940), 270, motion.Size{})
	require.NotEmpty(t, exit)
	last := exit[len(exit)-1]
	assert.Less(t, last.LatitudeDeg, 45.0-0.0006, "off its own runway")
	assert.Greater(t, last.LatitudeDeg, 44.99908, "and not at the line of the other")
}
