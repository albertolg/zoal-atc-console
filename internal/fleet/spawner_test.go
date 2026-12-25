package fleet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// rampH is a ramp with overlapping stands, as Toronto publishes it: H16, H15
// and H14 for a heavy, each with an A and a B for two narrow-bodies on the
// same spot.
var rampH = []navdata.Stand{
	{Name: "Ramp H16", LatitudeDeg: 43.683495, LongitudeDeg: -79.600137, Width: "E"},
	{Name: "Ramp H15", LatitudeDeg: 43.682891, LongitudeDeg: -79.59946, Width: "E"},
	{Name: "Ramp H14", LatitudeDeg: 43.682288, LongitudeDeg: -79.598767, Width: "E"},
	{Name: "Ramp H14B", LatitudeDeg: 43.68205, LongitudeDeg: -79.598748, Width: "C"},
	{Name: "Ramp H14A", LatitudeDeg: 43.682352, LongitudeDeg: -79.599087, Width: "C"},
	{Name: "Ramp H15B", LatitudeDeg: 43.682655, LongitudeDeg: -79.599428, Width: "C"},
	{Name: "Ramp H15A", LatitudeDeg: 43.682959, LongitudeDeg: -79.59977, Width: "C"},
	{Name: "Ramp H16B", LatitudeDeg: 43.683261, LongitudeDeg: -79.600109, Width: "C"},
	{Name: "Ramp H16A", LatitudeDeg: 43.683564, LongitudeDeg: -79.600449, Width: "C"},
}

func need(letter string, spanM float64) standNeed { return standNeed{letter: letter, spanM: spanM} }

// From the top of descent, three miles for every thousand feet to lose and ten
// to slow down, the destination is part of the bubble.
func TestTheDestinationJoinsTheBubbleAtTheTopOfDescent(t *testing.T) {
	toronto := motion.At(43.6772, -79.6306)
	const elevation = 569.0
	at := func(nm, altitudeFt float64) contract.AircraftState {
		p := motion.Destination(toronto, 90, nm)
		return contract.AircraftState{LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg, AltitudeFtMSL: altitudeFt}
	}
	// FL350: 34,431 feet to lose is 103 miles, and 10 more.
	assert.False(t, pastTopOfDescent(at(130, 35000), toronto, elevation), "still at cruise")
	assert.True(t, pastTopOfDescent(at(110, 35000), toronto, elevation), "at the top of descent")
	assert.True(t, pastTopOfDescent(at(40, 11000), toronto, elevation), "on the way down")

	onGround := at(5, elevation)
	onGround.OnGround = true
	assert.False(t, pastTopOfDescent(onGround, toronto, elevation), "on the ground there is no descent")
}

func TestDeparturesAreNotParkedThroughOneAnother(t *testing.T) {
	taken := map[string]bool{}
	var parked []navdata.Stand
	var spans []float64
	// A 777, a 737 MAX and two CRJs.
	for _, n := range []standNeed{need("E", 64.8), need("C", 35.9), need("C", 23.2), need("C", 23.2)} {
		stand := freeStand(rampH, taken, nil, n, "seed")
		if stand == nil {
			continue
		}
		taken[stand.Name] = true
		parked, spans = append(parked, *stand), append(spans, n.spanM)
	}
	require.GreaterOrEqual(t, len(parked), 3)
	for i := range parked {
		for j := i + 1; j < len(parked); j++ {
			a := motion.At(parked[i].LatitudeDeg, parked[i].LongitudeDeg)
			b := motion.At(parked[j].LatitudeDeg, parked[j].LongitudeDeg)
			assert.GreaterOrEqual(t, motion.DistanceNM(a, b)*motion.MetresPerNM, (spans[i]+spans[j])/2+wingtipClearM,
				"%s and %s wingtip to wingtip", parked[i].Name, parked[j].Name)
		}
	}
}

func TestAWideBodyIsNotPutOnANarrowStand(t *testing.T) {
	narrow := []navdata.Stand{rampH[3]}
	assert.Nil(t, freeStand(narrow, map[string]bool{}, nil, need("E", 64.8), "x"))
	assert.NotNil(t, freeStand(narrow, map[string]bool{}, nil, need("C", 35.9), "x"))
	assert.NotNil(t, freeStand(narrow, map[string]bool{}, nil, standNeed{}, "x"), "a type nobody publishes a size for fits")
}

// A gate is where an airliner is put, and the smallest that takes it.
func TestADepartureIsPutAtAGateThatSuitsIt(t *testing.T) {
	stands := []navdata.Stand{
		{Name: "Ramp 1", LatitudeDeg: 43.680, LongitudeDeg: -79.610, Kind: "misc", Width: "C"},
		{Name: "Gate 170", LatitudeDeg: 43.682, LongitudeDeg: -79.610, Kind: "gate", Width: "E"},
		{Name: "Gate 171", LatitudeDeg: 43.684, LongitudeDeg: -79.610, Kind: "gate", Width: "C"},
		{Name: "Tie down", LatitudeDeg: 43.686, LongitudeDeg: -79.610, Kind: "tie_down", Width: "C"},
	}
	assert.Equal(t, "Gate 171", freeStand(stands, map[string]bool{}, nil, need("C", 35.9), "x").Name)
	assert.Equal(t, "Gate 170", freeStand(stands, map[string]bool{}, nil, need("E", 64.8), "x").Name)
	assert.Equal(t, "Gate 170", freeStand(stands, map[string]bool{"Gate 171": true}, nil, need("C", 35.9), "x").Name,
		"a bigger gate before a ramp")
}

// The day's departures go all over the terminal, not to the first gates the
// file lists one after another.
func TestDeparturesAreSpreadAcrossTheTerminal(t *testing.T) {
	var stands []navdata.Stand
	for i := range 40 {
		stands = append(stands, navdata.Stand{Name: fmt.Sprintf("Gate %d", i), Kind: "gate", Width: "C",
			LatitudeDeg: 43.68, LongitudeDeg: -79.61 + float64(i)*0.001})
	}
	taken := map[string]bool{}
	first := 0
	for flight := range 6 {
		stand := freeStand(stands, taken, nil, need("C", 35.9), fmt.Sprint(1000+flight))
		require.NotNil(t, stand)
		taken[stand.Name] = true
		var n int
		_, _ = fmt.Sscanf(stand.Name, "Gate %d", &n)
		if n < 6 {
			first++
		}
	}
	assert.Less(t, first, 6, "not the first six gates in order")
}

// An aircraft already standing there, such as an arrival Ground parked or a
// real pilot at a gate, keeps its stand.
func TestADepartureIsNotPutWhereAnAircraftStands(t *testing.T) {
	stands := []navdata.Stand{{Name: "Gate 1", LatitudeDeg: 43.68, LongitudeDeg: -79.61, Kind: "gate", Width: "C"}}
	there := []parkedAircraft{{at: motion.At(43.68, -79.61), spanM: 35.9}}
	assert.Nil(t, freeStand(stands, map[string]bool{}, there, need("C", 35.9), "x"))
}

// One day's flying of a timetable flight has one name on every console and
// after every restart: the date it takes off, whenever it is spawned.
func TestATimetableFlightIsNamedForTheDayItTakesOff(t *testing.T) {
	f := timetable.Flight{ID: 5385, Takeoff: 10 * time.Minute} // 00:10 UTC
	before := time.Date(2026, 11, 26, 23, 55, 0, 0, time.UTC)
	until := ((f.Takeoff-timetable.TimeOfDay(before))%timetable.Day + timetable.Day) % timetable.Day
	assert.Equal(t, "ai:tt:5385:20261127", timetableFlightID(f, before, until), "a departure at 23:55 leaves tomorrow")

	after := time.Date(2026, 11, 27, 0, 40, 0, 0, time.UTC)
	since := ((timetable.TimeOfDay(after)-f.Takeoff)%timetable.Day + timetable.Day) % timetable.Day
	assert.Equal(t, "ai:tt:5385:20261127", timetableFlightID(f, after, -since), "captured in the air, the same flight")

	late := timetable.Flight{ID: 9, Takeoff: 23*time.Hour + 30*time.Minute}
	since = ((timetable.TimeOfDay(after)-late.Takeoff)%timetable.Day + timetable.Day) % timetable.Day
	assert.Equal(t, "ai:tt:9:20261126", timetableFlightID(late, after, -since), "airborne past midnight, it left yesterday")
}

func TestOnlyAStoppedOrDeadConsoleGivesAFlightBack(t *testing.T) {
	assert.True(t, givesBackFlown(aipilot.ReasonConsoleStopping))
	assert.True(t, givesBackFlown(aipilot.ReasonAbandoned))
	assert.False(t, givesBackFlown("left_the_bubble"))
	assert.False(t, givesBackFlown("parked"))
}

// A departure calls for its clearance ten minutes before it leaves the stand,
// which is fifteen before it takes off: at 12:00 one taking off at 12:40
// calls at 12:15; one taking off at 12:20 is already late and calls now; and
// one taking off at 00:30, seen at 23:50, calls at 00:05.
func TestADepartureCallsAgainstItsSchedule(t *testing.T) {
	noon := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, noon.Add(15*time.Minute), callTime(12*time.Hour+40*time.Minute, timetable.TimeOfDay(noon), noon))
	assert.Equal(t, noon, callTime(12*time.Hour+20*time.Minute, timetable.TimeOfDay(noon), noon))
	late := time.Date(2026, 11, 26, 23, 50, 0, 0, time.UTC)
	assert.Equal(t, late.Add(15*time.Minute), callTime(30*time.Minute, timetable.TimeOfDay(late), late), "00:05, across midnight")
}

// A departure is put at its stand three quarters of an hour before it takes
// off and stands there twenty minutes before it calls, so a pilot loading in
// at a field finds the next 45 minutes' departures already parked rather than
// watching each appear and call. One loaded at 12:00 taking off at 12:44 calls
// at 12:19, on its schedule.
func TestADepartureStandsBeforeItCalls(t *testing.T) {
	assert.Equal(t, 45*time.Minute, departBefore)
	assert.Equal(t, 20*time.Minute, departBefore-taxiOut-callBefore, "parked before its call")
	noon := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, noon.Add(19*time.Minute), callTime(12*time.Hour+44*time.Minute, timetable.TimeOfDay(noon), noon))
}

// A load run flies the same hour whenever it is made: -timetable-at puts the
// timetable's clock there, and it runs on in real time.
func TestTheTimetableCanBeFlownAtAChosenHour(t *testing.T) {
	afternoon := time.Date(2026, 11, 27, 15, 37, 0, 0, time.UTC)
	shift, err := timetableShift("11:45", afternoon)
	require.NoError(t, err)
	s := &spawner{shift: shift}
	assert.Equal(t, 11*time.Hour+45*time.Minute, s.timeOfDay(afternoon))
	assert.Equal(t, 12*time.Hour+25*time.Minute, s.timeOfDay(afternoon.Add(40*time.Minute)), "it runs on in real time")

	// A departure taking off at 12:10 on the timetable calls at 11:45 on it:
	// now, on the wall clock.
	assert.Equal(t, afternoon, callTime(12*time.Hour+10*time.Minute, s.timeOfDay(afternoon), afternoon))

	none, err := timetableShift("", afternoon)
	require.NoError(t, err)
	assert.Zero(t, none, "empty is the wall clock")
	_, err = timetableShift("quarter to twelve", afternoon)
	assert.Error(t, err)
	early, err := timetableShift("23:00", time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, 22*time.Hour, early, "across midnight, the shift is forward")
}

// A flight caught aloft flies the level its crew had set when it was recorded,
// which is the nearest thing on record to its clearance, and its filed cruise
// where nothing was heard.
func TestAFlightCaughtAloftFliesTheLevelItWasCleared(t *testing.T) {
	selected := 7000
	f := timetable.Flight{CruiseFt: 24000}
	assert.Equal(t, 7000, caughtAloftLevel(f, timetable.Point{SelectedAltFt: &selected}, legArriving))
	assert.Equal(t, 24000, caughtAloftLevel(f, timetable.Point{}, legDeparting))
	assert.Zero(t, caughtAloftLevel(timetable.Flight{}, timetable.Point{}, legDeparting))

	// Coming down, its cruise is behind it: cleared to that, it climbed back.
	altitude, down := 11264, -1500
	assert.Equal(t, 11000, caughtAloftLevel(f, timetable.Point{AltFt: &altitude, VerticalSpeedFPM: &down}, legArriving))

	// Level at 2,794 ft on final at Atlanta, one was sent back up to its
	// cruise and crossed the runway at 5,700 ft.
	final, level := 2794, 0
	onFinal := timetable.Point{AltFt: &final, VerticalSpeedFPM: &level}
	assert.Equal(t, 2800, caughtAloftLevel(f, onFinal, legArriving))
	assert.Equal(t, 24000, caughtAloftLevel(f, onFinal, legDeparting), "a climb that has levelled off still has its cruise ahead")
}

// The clearance it was given before it reached the console goes on the
// board every radar position reads, with its cruise above the level it is
// climbing to, so Departure and Center climb it as they climb any departure.
func TestAFlightCaughtAloftPutsItsClearanceOnTheBoard(t *testing.T) {
	now := time.Date(2026, 11, 28, 20, 50, 28, 0, time.UTC)
	f := timetable.Flight{Callsign: "RPA3500", Origin: "cyyz", Destination: "KORD", CruiseFt: 24000,
		SID: "GOPUP4", Route: "GOPUP4 HOCKE DCT WYNDE WYNDE2"}
	strip := caughtAloftStrip(f, "ai:tt:28059:20261128", "5067", 7000, 128_800_000, now)
	require.NoError(t, strip.Validate())
	assert.True(t, strip.Cleared())
	assert.True(t, strip.IssuedFrom("CYYZ"))
	assert.Equal(t, 7000, strip.AltitudeFt)
	assert.Equal(t, 24000, strip.CruiseAltitudeFt)
	assert.Equal(t, "GOPUP4", strip.DepartureProcedure)
	assert.Equal(t, "5067", strip.SquawkCode)
	assert.Equal(t, caughtAloftClearance("ai:tt:28059:20261128"), strip.ClearanceID)

	atCruise := caughtAloftStrip(f, "ai:tt:28059:20261128", "5067", 24000, 0, now)
	assert.Zero(t, atCruise.CruiseAltitudeFt, "cleared to its cruise: nothing more to expect")
}

// standAuthority is the shared stand authority as Redis keeps it: one holder a
// stand, and the holder re-taking it extends it.
type standAuthority struct {
	holds map[string]contract.StandHold
	err   error
}

func (a *standAuthority) Hold(_ context.Context, h contract.StandHold) (contract.StandHold, bool, error) {
	if a.err != nil {
		return contract.StandHold{}, false, a.err
	}
	if held, ok := a.holds[h.Key()]; ok && held.FlightID != h.FlightID {
		return held, false, nil
	}
	a.holds[h.Key()] = h
	return h, true, nil
}

func (a *standAuthority) Release(_ context.Context, facility, stand, flightID string) error {
	key := (&contract.StandHold{Facility: facility, Stand: stand}).Key()
	if a.holds[key].FlightID == flightID {
		delete(a.holds, key)
	}
	return nil
}

// Ground holds a stand for an arrival before anything stands on it. A
// departure passes that stand over, and the one it is boarded at is held for
// it.
func TestADepartureIsNotBoardedAtAStandHeldForAnArrival(t *testing.T) {
	stands := []navdata.Stand{
		{Name: "Gate A3", LatitudeDeg: 43.680, LongitudeDeg: -79.610, Kind: "gate", Width: "C"},
		{Name: "Gate A9", LatitudeDeg: 43.690, LongitudeDeg: -79.620, Kind: "gate", Width: "C"},
	}
	now := time.Date(2026, 12, 2, 12, 32, 0, 0, time.UTC)
	authority := &standAuthority{holds: map[string]contract.StandHold{}}
	_, mine, err := authority.Hold(context.Background(), contract.StandHold{
		Facility: "CYYZ", Stand: "Gate A3", FlightID: "ACA763", Until: now.Add(20 * time.Minute)})
	require.NoError(t, err)
	require.True(t, mine)

	s := &spawner{standHolds: authority, log: slog.New(slog.DiscardHandler)}
	f := timetable.Flight{ID: 780, Origin: "CYYZ"}
	until := standHeldUntil(now, 40*time.Minute)
	stand := s.standFor(context.Background(), stands, map[string]bool{}, nil, need("C", 35.9), f, "ai:tt:780", until)
	require.NotNil(t, stand)
	assert.Equal(t, "Gate A9", stand.Name, "never the gate Ground holds")
	held := authority.holds[(&contract.StandHold{Facility: "CYYZ", Stand: "Gate A9"}).Key()]
	assert.Equal(t, "ai:tt:780", held.FlightID, "held for the departure while it stands there")
	assert.Equal(t, now.Add(40*time.Minute), held.Until, "until its off-block time and a quarter of an hour")
	assert.Equal(t, "ACA763", authority.holds[(&contract.StandHold{Facility: "CYYZ", Stand: "Gate A3"}).Key()].FlightID)

	// With every gate held, there is nowhere to board it.
	assert.Nil(t, s.standFor(context.Background(), stands, map[string]bool{}, nil, need("C", 35.9), f, "ai:tt:999", until))

	// An authority that cannot be reached is not a gate somebody else has.
	down := &spawner{standHolds: &standAuthority{err: errors.New("redis down")}, log: slog.New(slog.DiscardHandler)}
	assert.NotNil(t, down.standFor(context.Background(), stands, map[string]bool{}, nil, need("C", 35.9), f, "ai:tt:1", until))
}

// A departure holds its stand from boarding until a quarter of an hour past
// its off-block time, and one boarded with less than its taxi time left holds
// it a quarter of an hour from now.
func TestADepartureHoldsItsStandPastItsOffBlockTime(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, now.Add(45*time.Minute), standHeldUntil(now, 45*time.Minute))
	assert.Equal(t, now.Add(15*time.Minute), standHeldUntil(now, 10*time.Minute))
}
