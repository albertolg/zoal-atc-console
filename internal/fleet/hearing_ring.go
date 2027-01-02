package fleet

import (
	"maps"
	"sort"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The hearing ring: beyond the bubble, a flight is flown while it is on a real
// pilot's channel within hearNM of them, because that pilot hears it. Within
// spawnNM everything is flown, heard or not, because it is drawn.
//
// The bubble alone leaves a pilot in cruise with a mostly empty frequency, and
// an aircraft crossing it is gone before it would be handed off. Flying only
// what is on the pilot's channel out to hearNM gives the population of an
// en-route sector with fewer aircraft than flying everything that near.
const (
	// hearNM is how far a flight on a pilot's channel is flown from them.
	hearNM = 80.0
	// hearDespawnNM is how far it goes before it stops being: the same five
	// miles of hysteresis as the bubble.
	hearDespawnNM = hearNM + despawnNM - spawnNM
	// channelCap is the most flights flown on one channel before another
	// caught aloft is left out, heard or drawn. A centre here can work its
	// whole facility on one channel, so without a cap a busy corridor puts
	// more traffic on it than one frequency can carry.
	channelCap = 12
)

// realPilot is a real pilot the traffic is flown around: where they are, and
// the channel they are listening on. Channel 0 hears nothing, as for the
// destination ahead of a pilot, which is a second centre for the bubble.
type realPilot struct {
	Position motion.Point
	Channel  contract.FrequencyHz
	// Flight is whose centre this is, so a pilot and the field ahead of them
	// share one allowance (allowance.go).
	Flight string
	// Arriving is the pilot on the way down to the field they filed to, which
	// arrivals are spaced from (metering.go).
	Arriving *arrival
}

// pilotPoints is where the pilots are, for the bubble.
func pilotPoints(pilots []realPilot) []motion.Point {
	out := make([]motion.Point, 0, len(pilots))
	for _, p := range pilots {
		out = append(out, p.Position)
	}
	return out
}

// pilotChannels is every channel a pilot is listening on.
func pilotChannels(pilots []realPilot) map[contract.FrequencyHz]bool {
	out := map[contract.FrequencyHz]bool{}
	for _, p := range pilots {
		if p.Channel != 0 {
			out[p.Channel] = true
		}
	}
	return out
}

// nearestHearingNM is how near a point is to the nearest pilot listening on channel,
// and false when none is.
func nearestHearingNM(pilots []realPilot, p motion.Point, channel contract.FrequencyHz) (float64, bool) {
	best, found := 0.0, false
	if channel == 0 {
		return 0, false
	}
	for _, pilot := range pilots {
		if pilot.Channel != channel {
			continue
		}
		if d := motion.DistanceNM(pilot.Position, p); !found || d < best {
			best, found = d, true
		}
	}
	return best, found
}

// stillFlown is whether a flown flight at p, tuned to channel, goes on being flown:
// it is inside the bubble, or within hearDespawnNM of a pilot listening on its
// channel.
func stillFlown(pilots []realPilot, p motion.Point, channel contract.FrequencyHz) bool {
	if !outsideBubble(pilotPoints(pilots), p) {
		return true
	}
	d, heard := nearestHearingNM(pilots, p, channel)
	return heard && d <= hearDespawnNM
}

// heardCandidate is a flight outside the bubble that could be flown because a pilot
// hears it, and the channel it would be tuned to.
type heardCandidate struct {
	candidate
	Channel contract.FrequencyHz
}

// chooseHeard is which heard candidates to start flying: those within hearNM
// of a pilot on their channel, nearest that pilot first (equal distances by
// ID), while the channel holds fewer than channelCap flown flights
// (onChannel, counted before) and the pilots it is near have room for it, which
// each one chosen takes. Never nil.
func chooseHeard(pilots []realPilot, candidates []heardCandidate, room *allowance, onChannel map[contract.FrequencyHz]int) []heardCandidate {
	type ranked struct {
		heardCandidate
		distance float64
	}
	var near []ranked
	for _, c := range candidates {
		if d, heard := nearestHearingNM(pilots, c.Position, c.Channel); heard && d <= hearNM {
			near = append(near, ranked{c, d})
		}
	}
	sort.Slice(near, func(i, j int) bool {
		if near[i].distance != near[j].distance {
			return near[i].distance < near[j].distance
		}
		return near[i].ID < near[j].ID
	})
	counts := map[contract.FrequencyHz]int{}
	maps.Copy(counts, onChannel)
	out := make([]heardCandidate, 0, len(near))
	for _, c := range near {
		if counts[c.Channel] >= channelCap || !room.take(c.Position) {
			continue
		}
		counts[c.Channel]++
		out = append(out, c.heardCandidate)
	}
	return out
}

// heldOutByChannel is the heard candidates left out of chosen because their channel
// has its channelCap of aircraft: what it held before (onChannel) and the chosen.
func heldOutByChannel(pilots []realPilot, candidates, chosen []heardCandidate, onChannel map[contract.FrequencyHz]int) []heardCandidate {
	counts, flown := map[contract.FrequencyHz]int{}, map[string]bool{}
	maps.Copy(counts, onChannel)
	for _, c := range chosen {
		counts[c.Channel]++
		flown[c.ID] = true
	}
	var out []heardCandidate
	for _, c := range candidates {
		if flown[c.ID] || counts[c.Channel] < channelCap {
			continue
		}
		if d, heard := nearestHearingNM(pilots, c.Position, c.Channel); heard && d <= hearNM {
			out = append(out, c)
		}
	}
	return out
}
