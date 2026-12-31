package approach

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// What became of a stream of arrivals into O'Hare (ohare_flow_internal_test.go), counted
// the way the simulated flights are, so that one can be set beside the other.

const (
	// Why one with Tower did not land: the last to land still on the runway, another
	// arrival beside or just ahead of it, or at its threshold and never on its final.
	ohareAroundRunway    = "runway"
	ohareAroundArrival   = "arrival"
	ohareAroundUncleared = "uncleared"
	// ohareLowFt is the height below which an arrival is counted as waiting.
	ohareLowFt = 9000.0
	// ohareOneFinalNM is the least that two on one final are ever brought to (7110.65 5-5-4).
	ohareOneFinalNM = 2.5
)

// ohareAircraftTally is what is counted of one aircraft.
type ohareAircraftTally struct {
	first   time.Time
	cleared time.Time
	left    float64
}

func (a *ohareAircraftTally) called(at time.Time) {
	if a.first.IsZero() {
		a.first = at
	}
}

type oharePair struct {
	seconds, severe int
}

// ohareRunwayTally is what is counted for one runway.
type ohareRunwayTally struct {
	Arrivals int `json:"arrivals"`
	// Cleared is approach clearances heard, and Landed the landings they gave.
	Cleared int `json:"cleared"`
	Landed  int `json:"landed"`
	// MostWaiting is the most arrivals low and not yet cleared at once, and Waiting how
	// many there were on average.
	MostWaiting int     `json:"most_waiting"`
	Waiting     float64 `json:"waiting"`
	// MinutesToClearance is the median from the first call to the first clearance heard.
	MinutesToClearance float64 `json:"minutes_to_clearance"`
	BackOut            int     `json:"back_out"`
	Bases              int     `json:"bases"`
	BaseTakenBack      int     `json:"base_taken_back"`
	ThroughFinal       int     `json:"through_final"`
	// CrossedFinal is every crossing before a clearance, whatever the heading: one sent back
	// out can cross its final pointing nearly away from the field.
	CrossedFinal    int `json:"crossed_final"`
	AroundRunway    int `json:"around_runway"`
	AroundArrival   int `json:"around_arrival"`
	AroundUncleared int `json:"around_uncleared"`
}

// ohareTally is what is counted for a whole stream.
type ohareTally struct {
	Runways map[string]*ohareRunwayTally `json:"runways"`
	// Pairs is pairs inside three miles and a thousand feet for twelve seconds or more,
	// and Severe those of them ever inside a mile and a half and five hundred feet.
	Pairs  int `json:"pairs"`
	Severe int `json:"severe"`
	// OneFinal is pairs cleared to one runway inside two and a half miles and a thousand
	// feet for twelve seconds or more, with Tower too, and OneFinalSevere as Severe is.
	OneFinal       int     `json:"one_final"`
	OneFinalSevere int     `json:"one_final_severe"`
	Hours          float64 `json:"hours"`
	// Decided is turns onto final and clearances decided. Beside is those with another
	// arrival already cleared for the same runway and less than finalGapNM apart to go, and
	// BesideElsewhere those where another position had cleared it.
	Decided         int `json:"decided"`
	Beside          int `json:"beside"`
	BesideElsewhere int `json:"beside_elsewhere"`
	// ToTower is the arrivals that reached Tower at least once, and MinutesEach how long
	// each was in the air here, landed or not.
	ToTower     int     `json:"to_tower"`
	MinutesEach float64 `json:"minutes_each"`
	Alerts      int     `json:"alerts"`
	Said        int     `json:"said"`
	// Unsaid is the calls out of date before the channel was free, and ToAct those of them
	// that told the pilot to do something.
	Unsaid int `json:"unsaid"`
	ToAct  int `json:"to_act"`
	// Words is all that was said, and Visuals the visual approaches among it.
	Words   int `json:"words"`
	Visuals int `json:"visuals"`

	pairs   map[[2]string]*oharePair
	finals  map[[2]string]*oharePair
	toTower map[string]bool
	samples int
	minutes float64
}

// baseTakenBackIn is how soon after a base a heading back out undoes it.
const baseTakenBackIn = 75 * time.Second

func newOhareTally() *ohareTally {
	return &ohareTally{Runways: map[string]*ohareRunwayTally{"27R": {}, "27C": {}, "28C": {}},
		pairs: map[[2]string]*oharePair{}, finals: map[[2]string]*oharePair{}, toTower: map[string]bool{}}
}

// decided counts what a position decided for an aircraft.
func (c *ohareTally) decided(s *ohareSky, a *ohareAircraft, events []contract.DomainEvent) {
	for _, event := range events {
		switch event.Kind {
		case eventVectorsAmended:
			amended, err := contract.DecodeEvent[vectorsAmended](contract.RoleApproach, event)
			require.NoError(s.t, err)
			if amended.Extended {
				c.Runways[a.runway].BackOut++
				if !a.baseAt.IsZero() && s.now.Sub(a.baseAt) < baseTakenBackIn {
					c.Runways[a.runway].BaseTakenBack++
				}
			}
			switch {
			case amended.Base:
				c.Runways[a.runway].Bases++
				a.baseAt = s.now
			case amended.Extended, amended.Again, amended.Away != "":
				a.baseAt = time.Time{}
			}
		case eventSafetyAlert:
			c.Alerts++
		case eventApproachCleared:
			c.Decided++
			beside, elsewhere := s.clearedBeside(a)
			if beside {
				c.Beside++
			}
			if elsewhere {
				c.BesideElsewhere++
			}
		}
	}
	a.cleared = s.hasClearance(a)
}

// hasClearance is whether the aircraft's own position has it cleared for its approach.
func (s *ohareSky) hasClearance(a *ohareAircraft) bool {
	snapshot, err := a.h.State(s.t.Context())
	require.NoError(s.t, err)
	if snapshot.Version == 0 {
		return false
	}
	var state State
	require.NoError(s.t, scenario.DecodeState(snapshot, &state))
	return state.Approach != nil
}

// clearedBeside is another arrival already cleared for this one's runway with less than
// finalGapNM between them to go, and whether another position cleared one.
func (s *ohareSky) clearedBeside(a *ohareAircraft) (found, elsewhere bool) {
	f := ohareFinal(a.runway)
	own := f.ownMiles(a.asFlown())
	for _, b := range s.aircraft {
		if b == a || b.runway != a.runway || !b.cleared || !s.flying(b) {
			continue
		}
		if out, _ := f.position(b.asFlown().LatitudeDeg, b.asFlown().LongitudeDeg); b.withTower && out <= 0 {
			// Over the runway, landing.
			continue
		}
		if math.Abs(own-f.ownMiles(b.asFlown())) < finalGapNM {
			found, elsewhere = true, elsewhere || b.position != a.position
		}
	}
	return found, elsewhere
}

// asFlown is where the aircraft is now, as a controller's picture has it.
func (a *ohareAircraft) asFlown() contract.AircraftState {
	now := a.flight.State
	return contract.AircraftState{LatitudeDeg: now.Position.LatitudeDeg, LongitudeDeg: now.Position.LongitudeDeg,
		AltitudeFtMSL: now.AltitudeFt, HeadingDeg: now.HeadingDeg, GroundTrackDeg: now.HeadingDeg, GroundTrackKnown: true,
		GroundspeedKts: now.GroundspeedKts}
}

func (c *ohareTally) unsaid(said *contract.Transmission) {
	c.Unsaid++
	if said.Category != contract.CategoryAdvisory {
		c.ToAct++
	}
}

// heard counts what an aircraft heard.
func (c *ohareTally) heard(s *ohareSky, a *ohareAircraft, said *contract.Transmission) {
	c.Said++
	c.Words += len(strings.Fields(said.Text))
	for _, element := range said.Elements {
		switch element.Kind {
		case contract.ElementClearedApproach, contract.ElementClearedVisual:
			c.Runways[a.runway].Cleared++
			if element.Kind == contract.ElementClearedVisual {
				c.Visuals++
			}
			if a.tally.cleared.IsZero() {
				a.tally.cleared = s.now
			}
		case contract.ElementContact:
			c.toTower[a.callsign] = true
		}
	}
}

func (c *ohareTally) around(a *ohareAircraft, why string) {
	switch tally := c.Runways[a.runway]; why {
	case ohareAroundRunway:
		tally.AroundRunway++
	case ohareAroundArrival:
		tally.AroundArrival++
	default:
		tally.AroundUncleared++
	}
}

// second counts what is seen in the sky each second.
func (c *ohareTally) second(s *ohareSky) {
	field := motion.At(s.field.LatitudeDeg, s.field.LongitudeDeg)
	waiting := map[string]int{}
	for i, a := range s.aircraft {
		if !s.flying(a) {
			continue
		}
		c.Hours += 1.0 / 3600
		f := ohareFinal(a.runway)
		at := a.flight.State
		out, left := f.position(at.Position.LatitudeDeg, at.Position.LongitudeDeg)
		if off := math.Abs(angleBetween(at.HeadingDeg, f.trueCourse)); !a.cleared && !a.withTower && at.AltitudeFt < ohareLowFt &&
			out > interceptMinNM && out < 35 && off > 30 && off < 150 && a.tally.left*left < 0 {
			c.Runways[a.runway].ThroughFinal++
		}
		if !a.cleared && !a.withTower && at.AltitudeFt < ohareLowFt && out > interceptMinNM && out < 45 && a.tally.left*left < 0 {
			c.Runways[a.runway].CrossedFinal++
		}
		a.tally.left = left
		if a.checkedIn && !a.cleared && !a.withTower && at.AltitudeFt < ohareLowFt && motion.DistanceNM(at.Position, field) < 60 {
			waiting[a.runway]++
		}
		for _, b := range s.aircraft[i+1:] {
			c.near(s, a, b)
			c.nearOnFinal(s, a, b)
		}
	}
	c.samples++
	for runway, tally := range c.Runways {
		tally.MostWaiting = max(tally.MostWaiting, waiting[runway])
		tally.Waiting += float64(waiting[runway])
	}
}

// near counts two aircraft close together. Two on parallel finals side by side are not,
// nor are two that are both with Tower.
func (c *ohareTally) near(s *ohareSky, a, b *ohareAircraft) {
	if !s.flying(b) || a.withTower && b.withTower {
		return
	}
	p, q := a.flight.State, b.flight.State
	high := math.Abs(p.AltitudeFt - q.AltitudeFt)
	if high >= 1000 {
		return
	}
	apart := motion.DistanceNM(p.Position, q.Position)
	if apart >= terminalMinimumNM {
		return
	}
	if a.runway != b.runway {
		if _, on := a.onFinal(); on {
			if _, also := b.onFinal(); also {
				return
			}
		}
	}
	key := [2]string{a.callsign, b.callsign}
	pair := c.pairs[key]
	if pair == nil {
		pair = &oharePair{}
		c.pairs[key] = pair
	}
	pair.seconds++
	if apart < 1.5 && high < 500 {
		pair.severe++
	}
}

// nearOnFinal counts two cleared to one runway close together, with Tower or not.
func (c *ohareTally) nearOnFinal(s *ohareSky, a, b *ohareAircraft) {
	if !s.flying(b) || a.runway != b.runway || !a.cleared && !a.withTower || !b.cleared && !b.withTower ||
		!a.callsBack.IsZero() || !b.callsBack.IsZero() {
		return
	}
	p, q := a.flight.State, b.flight.State
	high, apart := math.Abs(p.AltitudeFt-q.AltitudeFt), motion.DistanceNM(p.Position, q.Position)
	if high >= 1000 || apart >= ohareOneFinalNM {
		return
	}
	key := [2]string{a.callsign, b.callsign}
	pair := c.finals[key]
	if pair == nil {
		pair = &oharePair{}
		c.finals[key] = pair
	}
	pair.seconds++
	if apart < 1.5 && high < 500 {
		pair.severe++
	}
}

func (c *ohareTally) finish(s *ohareSky) {
	took := map[string][]float64{}
	for _, a := range s.aircraft {
		tally := c.Runways[a.runway]
		tally.Arrivals++
		if a.landed {
			tally.Landed++
		}
		if !a.tally.cleared.IsZero() {
			took[a.runway] = append(took[a.runway], a.tally.cleared.Sub(a.tally.first).Minutes())
		}
	}
	for runway, tally := range c.Runways {
		tally.Waiting = math.Round(tally.Waiting/float64(max(c.samples, 1))*10) / 10
		if minutes := took[runway]; len(minutes) > 0 {
			slices.Sort(minutes)
			tally.MinutesToClearance = math.Round(minutes[len(minutes)/2]*10) / 10
		}
	}
	for _, pair := range c.pairs {
		if pair.seconds < 12 {
			continue
		}
		c.Pairs++
		if pair.severe > 0 {
			c.Severe++
		}
	}
	for _, pair := range c.finals {
		if pair.seconds < 12 {
			continue
		}
		c.OneFinal++
		if pair.severe > 0 {
			c.OneFinalSevere++
		}
	}
	c.ToTower = len(c.toTower)
	c.MinutesEach = math.Round(c.Hours*60/float64(max(len(s.aircraft), 1))*10) / 10
}

// ohareKinds is the streams flown to compare one version of this controller with another.
var ohareKinds = []struct {
	name    string
	minutes int
	fill    func(s *ohareSky, seed int64)
}{
	{"recorded", 180, ohareRecorded},
	{"18 at 60 s", 80, func(s *ohareSky, seed int64) { ohareGenerated(s, seed, 18, 60, 2) }},
	{"30 at 40 s", 80, func(s *ohareSky, seed int64) { ohareGenerated(s, seed, 30, 40, 4) }},
	{"36 at 30 s", 80, func(s *ohareSky, seed int64) { ohareGenerated(s, seed, 36, 30, 4) }},
}

// A few arrivals from every side are all landed, and none is left without a clearance.
func TestArrivalsAtOhareAllLand(t *testing.T) {
	s := newOhare(t)
	ohareGenerated(s, 1, 8, 100, 2)
	flown := s.fly(50)
	assert.Equal(t, 8, flown.ToTower)
	landed := 0
	for _, runway := range flown.Runways {
		landed += runway.Landed
	}
	assert.Equal(t, 8, landed)
}

// TestMeasureOhareArrivals flies many streams and writes what was counted, one line of
// JSON for each. It takes minutes, so it is flown only when asked:
//
//	ZOAL_ATC_OHARE_STREAMS=20 ZOAL_ATC_OHARE_SEED=1 ZOAL_ATC_OHARE_OUT=/path/out.jsonl \
//	  go test -run TestMeasureOhareArrivals -parallel 4 ./internal/atc/approach/
//
// ZOAL_ATC_OHARE_KIND flies one kind of stream alone, and ZOAL_ATC_OHARE_NO_ORDER flies
// them without the landing order (beside_cleared.go).
func TestMeasureOhareArrivals(t *testing.T) {
	streams, err := strconv.Atoi(os.Getenv("ZOAL_ATC_OHARE_STREAMS"))
	if err != nil || streams <= 0 {
		t.Skip("set ZOAL_ATC_OHARE_STREAMS to fly")
	}
	first, _ := strconv.Atoi(os.Getenv("ZOAL_ATC_OHARE_SEED"))
	out, err := os.Create(os.Getenv("ZOAL_ATC_OHARE_OUT"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = out.Close() })
	lines := make(chan any)
	done := make(chan struct{})
	go func() {
		defer close(done)
		encoder := json.NewEncoder(out)
		for line := range lines {
			_ = encoder.Encode(line)
		}
	}()
	t.Run("streams", func(t *testing.T) {
		for _, kind := range ohareKinds {
			if only := os.Getenv("ZOAL_ATC_OHARE_KIND"); only != "" && only != kind.name {
				continue
			}
			for i := range streams {
				seed := int64(first + i)
				t.Run(kind.name, func(t *testing.T) {
					t.Parallel()
					s := newOhare(t)
					kind.fill(s, seed)
					lines <- map[string]any{"kind": kind.name, "seed": seed, "counted": s.fly(kind.minutes)}
				})
			}
		}
	})
	close(lines)
	<-done
}
