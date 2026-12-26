package routing_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// held is how much of the last five minutes each channel was held, and nobody
// waiting. reads counts how often it was asked.
type held struct {
	mu    sync.Mutex
	busy  map[contract.FrequencyHz]float64
	reads int
	fail  bool
}

func (h *held) set(busy map[contract.FrequencyHz]float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.busy = busy
}

func (h *held) Busy(_ context.Context, channel contract.FrequencyHz, _ frequency.Site, _ time.Duration, _ time.Time) (float64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reads++
	if h.fail {
		return 0, errors.New("unreachable")
	}
	return h.busy[channel], nil
}

func (h *held) WaitedFor(context.Context, contract.FrequencyHz, frequency.Site, time.Duration, time.Time) (time.Duration, int, error) {
	return 0, 0, nil
}

// sharing is Toronto with this many of its Arrival channels open, the record
// activation keeps in Redis, and the load. console makes one more console on
// the same record.
type sharing struct {
	t       *testing.T
	load    *held
	custody *redisstore.CustodyStore
	console func() *routing.Directory
	// staffed is a console whose positions open and close on this record.
	staffing *redisstore.StaffingStore
	staffed  func() *routing.Directory
}

func sharingArrivals(t *testing.T, channels int) *sharing {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	s := &sharing{t: t, load: &held{}, custody: redisstore.NewCustodyStore(client), staffing: redisstore.NewStaffingStore(client)}
	var stations []navdata.PublishedStation
	for _, hz := range torontoArrivals[:channels] {
		stations = append(stations, navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleApproach, FrequencyHz: hz, Name: "Toronto Arrival"})
	}
	directory := func(cfg routing.DirectoryConfig) *routing.Directory {
		cfg.Load, cfg.Handoffs = s.load, s.custody
		d, err := routing.NewDirectory(&arrivals{dataset(stations...)}, cfg)
		require.NoError(t, err)
		return d
	}
	s.console = func() *routing.Directory { return directory(routing.DirectoryConfig{}) }
	s.staffed = func() *routing.Directory { return directory(routing.DirectoryConfig{Staffing: s.staffing}) }
	return s
}

// overGate is the question asked of an aircraft half way in from a gate, near
// enough for its call to be Toronto's: a centre's handoff, or anything else a
// controller asks for.
func overGate(flight, gate string, handoff bool) contract.SectorQuery {
	p := corners[gate]
	return contract.SectorQuery{Flight: flight, Facility: "CYYZ", Role: contract.RoleApproach, Handoff: handoff,
		At: contract.AircraftState{LatitudeDeg: (43.677 + p.LatitudeDeg) / 2, LongitudeDeg: (-79.63 + p.LongitudeDeg) / 2, AltitudeFtMSL: 10000}}
}

func (s *sharing) ask(d *routing.Directory, query contract.SectorQuery) contract.StationView {
	s.t.Helper()
	station, _, err := d.Working(s.t.Context(), query)
	require.NoError(s.t, err)
	return station
}

// enroute is a flight a centre is working, as activation records it.
func (s *sharing) enroute(flight string) {
	s.t.Helper()
	require.NoError(s.t, s.custody.Note(s.t.Context(), flight, contract.RoleCenter, "CZYZ", "CZYZ_CTR"))
}

func (s *sharing) told(flight string, role contract.Role, station contract.StationView) {
	s.t.Helper()
	require.NoError(s.t, s.custody.Handed(s.t.Context(), flight, role, station.ID, station.FrequencyHz, time.Now()))
}

// crowded is the gate's channel held for this much, and every other for that.
func (s *sharing) crowded(gate contract.FrequencyHz, much, others float64) {
	busy := map[contract.FrequencyHz]float64{}
	for _, hz := range torontoArrivals {
		busy[hz] = others
	}
	busy[gate] = much
	s.load.set(busy)
}

// At a simulated O'Hare the gate gave one channel 12 arrivals at once, and it
// never said four in ten of its instructions.
func TestAFirstHandoffGoesToTheQuietPositionWhenTheGatesIsFarBusier(t *testing.T) {
	s := sharingArrivals(t, 4)
	d := s.console()
	s.enroute("a")
	gate := s.ask(d, overGate("a", "LINNG", false))
	s.crowded(gate.FrequencyHz, 0.9, 0.5)
	quiet := torontoArrivals[3]
	if gate.FrequencyHz == quiet {
		quiet = torontoArrivals[2]
	}
	s.load.busy[quiet] = 0.1

	assert.Equal(t, quiet, s.ask(d, overGate("a", "LINNG", true)).FrequencyHz)
	assert.Equal(t, gate, s.ask(d, overGate("a", "LINNG", false)), "a question that is no handoff is the gate's")
}

func TestArrivalsStayWithTheirGateShortOfTheMargin(t *testing.T) {
	s := sharingArrivals(t, 4)
	d := s.console()
	gate := s.ask(d, overGate("x", "LINNG", false))
	for _, load := range []struct {
		name         string
		much, others float64
	}{
		{"even", 0.8, 0.8}, {"just short of the margin", 0.80, 0.51}, {"and moving about under it", 0.79, 0.55},
		{"far busier than the others and still not half held", 0.49, 0},
	} {
		s.crowded(gate.FrequencyHz, load.much, load.others)
		for _, flight := range []string{"a", "b", "c"} {
			s.enroute(flight)
			assert.Equal(t, gate, s.ask(d, overGate(flight, "LINNG", true)), "%s: %s", load.name, flight)
		}
	}
}

// Between the offer, the words, the pilot's first call, a repeat and a second
// mayday, the load changes and the answer does not, on this console or another.
func TestAnAircraftToldAPositionKeepsItWhateverTheLoadDoes(t *testing.T) {
	s := sharingArrivals(t, 4)
	d, other := s.console(), s.console()
	s.enroute("a")
	gate := s.ask(d, overGate("a", "LINNG", false))
	s.crowded(gate.FrequencyHz, 0.9, 0.1)
	chosen := s.ask(d, overGate("a", "LINNG", true))
	require.NotEqual(t, gate, chosen)

	// Offered: the position has committed an answer, and the pilot has been
	// told nothing.
	require.NoError(t, s.custody.Note(t.Context(), "a", contract.RoleApproach, "CYYZ", chosen.ID))
	s.crowded(chosen.FrequencyHz, 1, 0)
	assert.Equal(t, chosen, s.ask(d, overGate("a", "LINNG", true)), "the offer is not made again to somebody else")

	s.told("a", contract.RoleApproach, chosen)
	reads := s.load.reads
	for _, console := range []*routing.Directory{d, other} {
		assert.Equal(t, chosen, s.ask(console, overGate("a", "LINNG", true)), "a second mayday")
		assert.Equal(t, chosen, s.ask(console, overGate("a", "LINNG", false)), "the frequency asked for")
		assert.Equal(t, chosen, s.ask(console, overGate("a", "BOXUM", true)), "over another gate")
		called, found, err := console.Calling(t.Context(), s.custody, "a", "", chosen.FrequencyHz, overGate("a", "LINNG", false).At)
		require.NoError(t, err)
		require.True(t, found, "the pilot's first call")
		assert.Equal(t, chosen.ID, called.ID)
	}
	assert.Equal(t, reads, s.load.reads, "load is not read for an aircraft already told")

	// Told it by the load, not by the gate: that holds where the gate chose, too.
	s.enroute("b")
	s.crowded(gate.FrequencyHz, 0.2, 0.2)
	require.Equal(t, gate, s.ask(d, overGate("b", "LINNG", true)))
	s.told("b", contract.RoleApproach, gate)
	s.crowded(gate.FrequencyHz, 1, 0)
	assert.Equal(t, gate, s.ask(other, overGate("b", "LINNG", true)))
}

// goingAround is Tower's question for an arrival that did not land.
func goingAround(flight, gate string) contract.SectorQuery {
	query := overGate(flight, gate, false)
	query.GoAround = true
	return query
}

// landing is a flight this Approach position worked and gave to Tower.
func (s *sharing) landing(flight string, worked contract.StationView) {
	s.t.Helper()
	s.enroute(flight)
	require.NoError(s.t, s.custody.Note(s.t.Context(), flight, contract.RoleApproach, "CYYZ", worked.ID))
	s.told(flight, contract.RoleTower, contract.StationView{ID: "CYYZ_TWR", FrequencyHz: 118_700_000})
}

// A go-around is over the field, where every one off the same runway has the
// same bearing: at a simulated O'Hare 27 of 30 were sent to one channel. It goes
// back to who last worked it, and keeps that when the pilot then reports it.
func TestAGoAroundGoesBackToThePositionThatLastWorkedIt(t *testing.T) {
	s := sharingArrivals(t, 4)
	d, other := s.console(), s.console()
	gate := s.ask(d, overGate("a", "IMEBA", false))
	offered, last := s.ask(d, overGate("a", "NAKBO", false)), s.ask(d, overGate("a", "LINNG", false))
	require.NotEqual(t, gate, last)

	// One position was only offered it, or phoned about it, before the other
	// worked it.
	require.NoError(t, s.custody.Note(t.Context(), "a", contract.RoleApproach, "CYYZ", offered.ID))
	s.landing("a", last)
	assert.Equal(t, last, s.ask(d, goingAround("a", "IMEBA")))

	// Tower names only the channel. The pilot reports it over another gate, and
	// the channel has filled up.
	s.told("a", contract.RoleApproach, contract.StationView{FrequencyHz: last.FrequencyHz})
	s.crowded(last.FrequencyHz, 1, 0)
	assert.Equal(t, last, s.ask(other, goingAround("a", "NAKBO")))
}

// A pilot already sent somewhere is not moved to who worked them before.
func TestAGoAroundAlreadyToldAChannelKeepsIt(t *testing.T) {
	s := sharingArrivals(t, 4)
	d := s.console()
	last, told := s.ask(d, overGate("a", "LINNG", false)), s.ask(d, overGate("a", "IMEBA", false))
	s.landing("a", last)
	s.told("a", contract.RoleApproach, contract.StationView{FrequencyHz: told.FrequencyHz})
	assert.Equal(t, told, s.ask(d, goingAround("a", "NAKBO")))
}

func TestAGoAroundNobodyHereWorkedIsTheGates(t *testing.T) {
	s := sharingArrivals(t, 4)
	d := s.console()
	gate, last := s.ask(d, overGate("a", "IMEBA", false)), s.ask(d, overGate("a", "LINNG", false))
	assert.Equal(t, gate, s.ask(d, goingAround("a", "IMEBA")), "no record")

	s.landing("b", contract.StationView{ID: "CYHM_APP"})
	assert.Equal(t, gate, s.ask(d, goingAround("b", "IMEBA")), "another field's Approach")

	// The same flight taking off again, sent to Approach over the field.
	s.landing("c", last)
	assert.Equal(t, gate, s.ask(d, overGate("c", "IMEBA", false)), "a departure is no go-around")
}

func TestAGoAroundIsNotSentToAPositionThatHasClosed(t *testing.T) {
	s := sharingArrivals(t, 4)
	d := s.console()
	last := s.ask(d, overGate("a", "NAKBO", false))
	s.landing("a", last)
	var open []routing.OpenPosition
	stations, err := d.At(t.Context(), "CYYZ")
	require.NoError(t, err)
	for _, station := range stations {
		if station.ID != last.ID {
			open = append(open, routing.OpenPosition{Station: station.ID, Since: time.Now()})
		}
	}
	require.Len(t, open, 3)
	require.NotEqual(t, stations[0].ID, last.ID, "the first published never closes")
	won, err := s.staffing.Replace(t.Context(), "CYYZ", contract.RoleApproach, 0, routing.Staffed{Open: open, CheckedAt: time.Now()})
	require.NoError(t, err)
	require.True(t, won)

	d = s.staffed()
	gate := s.ask(d, overGate("a", "NAKBO", false))
	require.NotEqual(t, last, gate)
	assert.Equal(t, gate, s.ask(d, goingAround("a", "NAKBO")))
}

func TestWithNoRecordOrNoLoadTheGateDecides(t *testing.T) {
	s := sharingArrivals(t, 4)
	d := s.console()
	gate := s.ask(d, overGate("a", "LINNG", false))
	s.crowded(gate.FrequencyHz, 1, 0)
	assert.Equal(t, gate, s.ask(d, overGate("a", "LINNG", true)), "a flight nobody has a record of")
	assert.Equal(t, gate, s.ask(d, overGate("", "LINNG", true)), "no flight named")

	s.enroute("a")
	s.load.fail = true
	assert.Equal(t, gate, s.ask(d, overGate("a", "LINNG", true)), "a load that cannot be read")
	s.load.fail = false
	require.NotEqual(t, gate, s.ask(d, overGate("a", "LINNG", true)))

	gone, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	require.NoError(t, gone.Close())
	s.custody = redisstore.NewCustodyStore(gone)
	assert.Equal(t, gate, s.ask(s.console(), overGate("a", "LINNG", true)), "Redis unreadable")
}

func TestAFieldWithOneApproachChannelIsNotAskedAboutLoad(t *testing.T) {
	s := sharingArrivals(t, 1)
	s.enroute("a")
	s.crowded(torontoArrivals[0], 1, 0)
	_, found, err := s.console().Working(t.Context(), overGate("a", "LINNG", true))
	require.NoError(t, err)
	assert.False(t, found, "nothing to choose between")
	assert.Zero(t, s.load.reads)
}
