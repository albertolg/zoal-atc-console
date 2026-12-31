package fleet

import (
	"sort"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

// The bubble (docs/architecture/traffic.md, "The bubble"): only the sky near a
// real pilot is flown.
const (
	// spawnNM is how near a real pilot a flight has to be to be flown.
	spawnNM = 30.0
	// despawnNM is how far from every real pilot a flown flight goes before it
	// stops being flown: wider than spawnNM, so one on the edge does not
	// flicker in and out.
	despawnNM = 35.0
	// fleetCap is the most flights flown around one pilot, or around several
	// near enough to share (allowance.go). A larger number puts more traffic
	// around one field than its runways and channels can work.
	fleetCap = 50
)

// nearestPilotNM is how far a point is from the nearest of the pilots, in nautical
// miles, and false when there are no pilots.
func nearestPilotNM(pilots []motion.Point, p motion.Point) (float64, bool) {
	if len(pilots) == 0 {
		return 0, false
	}

	minDist := motion.DistanceNM(pilots[0], p)
	for i := 1; i < len(pilots); i++ {
		dist := motion.DistanceNM(pilots[i], p)
		if dist < minDist {
			minDist = dist
		}
	}
	return minDist, true
}

// insideBubble is whether a point is within spawnNM of any pilot.
func insideBubble(pilots []motion.Point, p motion.Point) bool {
	dist, ok := nearestPilotNM(pilots, p)
	return ok && dist <= spawnNM
}

// outsideBubble is whether a flown flight at p has left: farther than despawnNM
// from every pilot. With no pilots at all, everything has left.
func outsideBubble(pilots []motion.Point, p motion.Point) bool {
	if len(pilots) == 0 {
		return true
	}

	dist, _ := nearestPilotNM(pilots, p)
	return dist > despawnNM
}

// candidate is a flight that could be flown, and where it is.
type candidate struct {
	ID       string
	Position motion.Point
}

// chooseInBubble is which candidates to start flying: those inside the bubble
// and not already flown (flown[ID]), nearest a pilot first, equal distances by
// ID, and only while the pilots they are near have room for them, which each
// one chosen takes. Never nil.
func chooseInBubble(pilots []motion.Point, candidates []candidate, flown map[string]bool, room *allowance) []candidate {
	var available []candidate
	for _, c := range candidates {
		if !flown[c.ID] && insideBubble(pilots, c.Position) {
			available = append(available, c)
		}
	}

	sort.Slice(available, func(i, j int) bool {
		distI, _ := nearestPilotNM(pilots, available[i].Position)
		distJ, _ := nearestPilotNM(pilots, available[j].Position)
		if distI != distJ {
			return distI < distJ
		}
		return available[i].ID < available[j].ID
	})

	chosen := []candidate{}
	for _, c := range available {
		if room.take(c.Position) {
			chosen = append(chosen, c)
		}
	}
	return chosen
}
