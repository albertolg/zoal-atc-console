package fleet

import (
	"maps"
	"sort"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The hearing ring (#1277): beyond the bubble, a flight is flown while it is
// on a real pilot's channel within hearNM of them, because that pilot hears
// it. insideBubble spawnNM everything is flown, heard or not, because it is drawn.
//
// Thirty miles alone left a pilot in cruise with an empty frequency 31% of
// the time, and an aircraft it did catch lived about five minutes: long
// enough to check in, never long enough to be handed off. Flying what is on
// the pilot's channel out to eighty miles keeps about ten aircraft on it, the
// population of a real en-route sector, for a quarter fewer aircraft than
// flying everything within eighty miles. One that leaves the ring while still
// on the channel just goes quiet.
const (
	// hearNM is how far a flight on a pilot's channel is flown from them.
	hearNM = 80.0
	// hearDespawnNM is how far it goes before it stops being: the same five
	// miles of hysteresis as the bubble.
	hearDespawnNM = hearNM + despawnNM - spawnNM
	// channelCap is the most flights flown on one channel before another
	// caught aloft is left out, heard or drawn. It used to bound only the
	// heard ones, and inside the bubble nothing bounded a channel at all
	// (Approach A86). A centre here works its whole
	// facility on one channel, so eighty miles of a busy corridor is more than
	// one frequency carries: out of Chicago it measured 225 exchanges an hour,
	// with 47 check-ins in one minute when the pilot changed channel.
	channelCap = 12
)

// realPilot is a real pilot the traffic is flown around: where they are, and the
// channel they are listening on. Channel 0 hears nothing, which is what a
// destination ahead of a pilot is (#1187).
type realPilot struct {
	Position motion.Point
	Channel  contract.FrequencyHz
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
// (onChannel, counted before) and the fleet fewer than fleetCap (flown). Never nil.
func chooseHeard(pilots []realPilot, candidates []heardCandidate, flown int, onChannel map[contract.FrequencyHz]int) []heardCandidate {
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
		if flown+len(out) >= fleetCap {
			break
		}
		if counts[c.Channel] >= channelCap {
			continue
		}
		counts[c.Channel]++
		out = append(out, c.heardCandidate)
	}
	return out
}
