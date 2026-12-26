package surveillance

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

const (
	// rebuildsAtOnce is how many areas' pictures are assembled side by side.
	rebuildsAtOnce = 4
	// rebuildWithin is how long one of them may take.
	rebuildWithin = 5 * time.Second
	// rebuildTries is how many times in each interval an area is tried that
	// another console assembled last, or that failed.
	rebuildTries = 8
)

// filed is what an area's picture has yet to show: the revision of the newest
// report filed there, and the event that brought it.
//
// A picture read after a report was filed holds every report with an earlier
// revision, because the store gives revisions out as it files. So of two
// pictures of one area, the one with the later revision has everything the
// other has, and the one the store refuses loses nobody's position.
type filed struct {
	revision uint64
	cause    event.Envelope
}

// rebuilds is the areas waiting for a picture.
type rebuilds struct {
	mu      sync.Mutex
	waiting map[string]filed
	wake    chan struct{}
}

func newRebuilds() *rebuilds {
	return &rebuilds{waiting: map[string]filed{}, wake: make(chan struct{}, 1)}
}

func (r *rebuilds) add(areas map[string]filed) {
	if len(areas) == 0 {
		return
	}
	r.mu.Lock()
	for area, last := range areas {
		if last.revision > r.waiting[area].revision {
			r.waiting[area] = last
		}
	}
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *rebuilds) take() map[string]filed {
	r.mu.Lock()
	defer r.mu.Unlock()
	taken := r.waiting
	r.waiting = map[string]filed{}
	return taken
}

// keepPictures assembles the pictures of the areas reports were filed in, until
// the context ends. An area is assembled once at a time, and the next time
// covers everything filed meanwhile, so the work grows with the areas in use
// and not with the reports.
func (w *Worker) keepPictures(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.rebuilds.wake:
		}
		left := w.assembleAll(ctx, w.rebuilds.take())
		if len(left) == 0 {
			continue
		}
		// The wake that add leaves comes straight back to these, so not before a
		// moment has passed.
		w.rebuilds.add(left)
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(w.config.Rebuild, DefaultRebuild) / rebuildTries):
		}
	}
}

// assembleAll assembles these areas' pictures and is those that still wait: not
// due yet, or not assembled.
func (w *Worker) assembleAll(ctx context.Context, areas map[string]filed) map[string]filed {
	left := map[string]filed{}
	var mu sync.Mutex
	var working sync.WaitGroup
	lanes := make(chan struct{}, rebuildsAtOnce)
	for area, last := range areas {
		lanes <- struct{}{}
		working.Go(func() {
			defer func() { <-lanes }()
			within, cancel := context.WithTimeout(ctx, rebuildWithin)
			defer cancel()
			done, err := w.assemble(within, area, last)
			if err != nil && ctx.Err() == nil {
				w.log.Warn("traffic picture not assembled; trying again", "facility", area, "error", err)
			}
			if !done {
				mu.Lock()
				defer mu.Unlock()
				left[area] = last
			}
		})
	}
	working.Wait()
	return left
}

// assemble makes and saves one area's picture, if it is due, and reports
// whether it did.
func (w *Worker) assemble(ctx context.Context, area string, last filed) (bool, error) {
	if w.config.Rebuild > 0 {
		due, err := w.reports.Due(ctx, area, w.config.Rebuild)
		if err != nil || !due {
			return false, err
		}
	}
	now := w.config.Now()
	participants, err := w.reports.Participants(ctx, area, now, w.config.Coast)
	if err != nil {
		return false, err
	}
	for i := range participants {
		participants[i].Stale = now.Sub(participants[i].ObservedAt) > w.config.ParticipantFreshness
	}
	tracks := Tracks(participants)
	saved, err := w.pictures.SavePicture(ctx, Picture{
		FacilityID: area, Revision: last.revision, ObservedAt: now, Tracks: tracks,
	})
	if err != nil {
		return false, err
	}
	if !saved {
		w.log.Debug("ignored an older facility picture", "facility", area, "revision", last.revision)
		return true, nil
	}
	changed, err := event.New(fmt.Sprintf("%s:%d:tracks", area, last.revision),
		event.TypeWorldTrackChanged, now, Changed{
			FacilityID: area, Revision: last.revision, Tracks: len(tracks), ObservedAt: now,
		})
	if err != nil {
		return true, err
	}
	changed.Trace(last.cause)
	_, err = w.stream.Publish(ctx, ChangedStream, changed)
	return true, err
}
