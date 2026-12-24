package surveillance

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Picture is the latest canonical traffic projection for one facility or
// airspace partition. It contains both participants and observed traffic.
type Picture struct {
	FacilityID string    `json:"facility_id"`
	Revision   uint64    `json:"revision"`
	ObservedAt time.Time `json:"observed_at"`
	Tracks     []Track   `json:"tracks"`
}

func (p *Picture) Validate() error {
	if strings.TrimSpace(p.FacilityID) == "" || p.Revision == 0 || p.ObservedAt.IsZero() {
		return fmt.Errorf("surveillance: facility, revision and observation time are required")
	}
	seen := map[string]bool{}
	for _, track := range p.Tracks {
		if strings.TrimSpace(track.ID) == "" {
			return fmt.Errorf("surveillance: track id is required")
		}
		if seen[track.ID] {
			return fmt.Errorf("surveillance: duplicate track %s", track.ID)
		}
		seen[track.ID] = true
		if track.Class == "" || track.LastSeen.IsZero() {
			return fmt.Errorf("surveillance: track %s needs class and last_seen", track.ID)
		}
	}
	return nil
}

func (p *Picture) SortedTracks() []Track {
	tracks := append([]Track(nil), p.Tracks...)
	sort.SliceStable(tracks, func(i, j int) bool {
		if tracks[i].Class != tracks[j].Class {
			return tracks[i].Class < tracks[j].Class
		}
		return tracks[i].ID < tracks[j].ID
	})
	return tracks
}

type PictureStore interface {
	// SavePicture stores picture only when its revision is not older than the
	// current projection. The boolean is false when a late HA worker lost that
	// race and its picture was deliberately ignored.
	SavePicture(context.Context, Picture) (bool, error)
}

// Latest is every aircraft on several pictures once, as its newest report
// has it, judged against now rather than against when each picture was
// assembled.
//
// A reporter is filed into every area within reach of it, and an area's
// picture is rebuilt only when somebody reports into it. So an area an
// aircraft has left, or that it was alone in when its link dropped, keeps a
// copy of it frozen at the last rebuild, still marked connected, until the
// picture expires. Taking whichever picture came first drew a reconnected
// pilot where they had been two minutes before, or, when the frozen copy was
// the only one left, as connected when nothing was reporting. Here the newest
// report wins; one older than freshness is a stale participant whatever its
// picture said, and one older than coast is gone. A track with no LastSeen
// cannot be judged and is kept as it is.
func Latest(pictures []Picture, now time.Time, freshness, coast time.Duration) []Track {
	newest := map[string]Track{}
	for _, picture := range pictures {
		for _, track := range picture.Tracks {
			held, seen := newest[track.ID]
			if !seen || track.LastSeen.After(held.LastSeen) {
				newest[track.ID] = track
			}
		}
	}
	tracks := make([]Track, 0, len(newest))
	for _, track := range newest {
		if !track.LastSeen.IsZero() {
			age := now.Sub(track.LastSeen)
			if coast > 0 && age > coast {
				continue
			}
			if freshness > 0 && age > freshness {
				track.Connected = false
				if track.Class == contract.TrackParticipant {
					track.Class = contract.TrackStaleParticipant
				}
			}
		}
		tracks = append(tracks, track)
	}
	sort.Slice(tracks, func(i, j int) bool { return tracks[i].ID < tracks[j].ID })
	return tracks
}
