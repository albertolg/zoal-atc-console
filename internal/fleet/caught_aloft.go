package fleet

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// flyAirborne boards a flight caught in the air, from its recorded track, on
// the channel its own pilot would be on there (captureStation), with a
// discrete code and the clearance it would already have. One with no gap to
// land in (metering.go), whose channel is full, or with another aircraft near it
// (entry_clear.go) is left out for now.
//
// heardOn is the channel a flight outside the bubble was chosen for being
// heard on; 0 is a flight inside it, flown whatever its channel.
func (s *spawner) flyAirborne(ctx context.Context, f timetable.Flight, p timetable.Point, now time.Time, heardOn contract.FrequencyHz, with *aloft) {
	if s.airframeAboard(f) {
		return // boarded this very tick, as another of its flights
	}
	heading := 0.0
	if p.TrackDeg != nil {
		heading = float64(*p.TrackDeg)
	}
	state := motion.State{Position: motion.At(p.LatDeg, p.LonDeg), AltitudeFt: float64(*p.AltFt),
		HeadingDeg: heading, GroundspeedKts: float64(*p.GroundspeedKts)}
	since := ((s.timeOfDay(now)-f.Takeoff)%timetable.Day + timetable.Day) % timetable.Day
	flightID := timetableFlightID(f, now, -since)
	// Its departure is behind it; its arrival is still to be flown.
	f, lands := s.refit(ctx, f, flightID, geo.At(p.LatDeg, p.LonDeg), false)
	landing, arriving := s.arrivalOf(ctx, f, flightID, state.Position)
	if arriving && landing.ToGoNM < tooLateNM && !goingUp(p) {
		s.wait(f, now, "too_near_to_land", landing.Runway, 0)
		return
	}
	if arriving {
		runway, room := runwayWithRoom(with.arrivals, landing, lands.Others)
		if !room {
			s.wait(f, now, "no_room_to_land", landing.Runway, 0)
			return
		}
		if runway != landing.Runway {
			// Filed, so that every controller gives it this one.
			landing.Runway, f.ArrivalRunway = runway, runway
		}
	}
	fixes := s.route(ctx, f, state.Position)
	path := capturePath(s.airportPoint(ctx, f.Origin), s.airportPoint(ctx, f.Destination), fixes)
	toward := leg(path, state.Position, p.VerticalSpeedFPM)
	tuned, found, err := captureStation(ctx, s.data.dataset, s.data.directory, f, state.Position, state.AltitudeFt, toward)
	if err != nil || !found {
		return
	}
	channel := tuned.Channel
	if heardOn != 0 && channel != heardOn {
		// Refitted to the runways in use, it would be on a channel no pilot
		// hears. It is not flown, nor asked about again for tunedFor.
		if s.tunedAt == nil {
			s.tunedAt = map[int64]tuning{}
		}
		s.tunedAt[f.ID] = tuning{channel: channel, at: now}
		return
	}
	if with.onChannel[channel] >= channelCap {
		s.wait(f, now, "channel_full", landing.Runway, channel)
		return
	}
	// Last, because it reads every flight there is: only one that would be flown now asks.
	if clear, err := s.clearSky(ctx, state); err != nil {
		s.log.Warn("traffic near a flight not read", "callsign", f.Callsign, "error", err)
		s.wait(f, now, "traffic_not_read", landing.Runway, channel)
		return
	} else if !clear {
		s.wait(f, now, "traffic_near", landing.Runway, channel)
		return
	}
	code := s.squawk(ctx, flightID)
	base := wire.TelemetrySnapshot{COM1FreqMHz: float64(channel) / 1e6, ActiveCOM: 1, TransponderCode: code}
	fl := motion.Airborne(state, motion.PerformanceOf(f.ICAOType))
	level := caughtAloftLevel(f, p, toward)
	if level > 0 {
		fl.Altitude(float64(level))
	}
	switch high := state.AltitudeFt >= motion.SpeedLimitFt; {
	case !comingDown(p) && (goingUp(p) || high):
		// Its speed is where its climb had got to, not one it was assigned.
		fl.Speed(0)
	case high:
		// Coming down, what it keeps is its airspeed: SWA4578, taken over at 442
		// knots high up, had still 442 at 13,500 feet, 24 miles from Denver.
		fl.KeepAirspeed()
	default:
		// Low, or level near a field, it is flown at the airspeed it was slowed to.
	}
	if !s.board(ctx, f, flightID, fl, fixes, base, 0, now) {
		// Not flown here. Another console flying it holds the same code under
		// the same flight ID; otherwise nobody squawks it, and it goes back.
		if _, elsewhere := s.refused[f.ID]; !elsewhere && s.codes != nil {
			if err := s.codes.Release(context.WithoutCancel(ctx), flightID, fmt.Sprintf("%04d", code)); err != nil {
				s.log.Warn("traffic flight's code not given back", "flight_id", flightID, "error", err)
			}
		}
		return
	}
	with.onChannel[channel]++
	if arriving {
		with.arrivals = append(with.arrivals, landing)
	}
	// Set on the radio as well as the first frame, so a console that adopts
	// the aircraft flies it on with the same code.
	s.cockpit.Squawk(flightID, fmt.Sprintf("%04d", code))
	departureFrequency := contract.FrequencyHz(0)
	if tuned.Role == contract.RoleDeparture {
		departureFrequency = channel
	}
	if s.strips != nil {
		strip := caughtAloftStrip(f, flightID, fmt.Sprintf("%04d", code), level, departureFrequency, now)
		if pastItsCruise(p, toward) {
			// Written there, its cruise is a level it is to be climbed to.
			strip.CruiseAltitudeFt = 0
		}
		if _, err := s.strips.Post(ctx, strip); err != nil {
			s.log.Warn("traffic flight's clearance not put on the board", "flight_id", flightID, "error", err)
		}
	}
	s.log.Info("traffic flight caught aloft", "flight_id", flightID, "position", tuned.ID,
		"role", tuned.Role, "leg", tuned.Leg.String(), "frequency_hz", channel, "cleared_ft", level,
		"squawk", fmt.Sprintf("%04d", code))
}

// caughtAloftLevel is the level a flight caught aloft was cleared to: the
// altitude set on its autopilot when it was recorded, or its filed cruise
// where none was heard. One coming down with none heard is cleared to the
// thousand feet below it, and one level on its way in to the level it is at:
// its cruise is behind it, and it would climb back. Zero where neither is
// known, and it holds the level it is at.
func caughtAloftLevel(f timetable.Flight, p timetable.Point, toward captureLeg) int {
	if p.SelectedAltFt != nil && *p.SelectedAltFt > 0 {
		return *p.SelectedAltFt
	}
	if comingDown(p) && p.AltFt != nil {
		return *p.AltFt / 1000 * 1000
	}
	if pastItsCruise(p, toward) && p.AltFt != nil {
		return (*p.AltFt + 50) / 100 * 100
	}
	return max(f.CruiseFt, 0)
}

// pastItsCruise is a flight that has left its cruise for its destination:
// coming down, or level on the arriving half of its route.
func pastItsCruise(p timetable.Point, toward captureLeg) bool {
	return comingDown(p) || toward == legArriving && !goingUp(p)
}

// comingDown and goingUp are a recorded vertical speed that says which way the
// flight was going.
func comingDown(p timetable.Point) bool {
	return p.VerticalSpeedFPM != nil && *p.VerticalSpeedFPM <= -captureVerticalFPM
}

func goingUp(p timetable.Point) bool {
	return p.VerticalSpeedFPM != nil && *p.VerticalSpeedFPM >= captureVerticalFPM
}

// caughtAloftClearance is the identity of the clearance a flight caught aloft
// was given before it reached this console: one per flight, so the cockpit can
// take it down when the flight ends without touching one a controller issued.
func caughtAloftClearance(flightID string) string { return flightID + ":caught-aloft" }

// caughtAloftStrip is that clearance as the strip every position after
// Delivery works from. Without a strip a radar position has no level to climb
// the aircraft to, and answers its check-in with "radar contact" alone.
//
// The filed cruise is written beside the cleared level only where it is
// higher, as Delivery writes a departure's "expect" level.
func caughtAloftStrip(f timetable.Flight, flightID, code string, levelFt int, departureFrequency contract.FrequencyHz, now time.Time) contract.Strip {
	strip := contract.Strip{
		FlightID: flightID, Facility: strings.ToUpper(strings.TrimSpace(f.Origin)), Callsign: f.Callsign, IFR: true,
		DestinationICAO: strings.ToUpper(strings.TrimSpace(f.Destination)), Route: strings.TrimSpace(f.Route),
		DepartureProcedure: strings.TrimSpace(f.SID), AltitudeFt: levelFt,
		DepartureFrequencyHz: departureFrequency, SquawkCode: code,
		ClearanceID: caughtAloftClearance(flightID), IssuedBy: "timetable", IssuedAt: now, ReadBack: true,
	}
	if f.CruiseFt > levelFt {
		strip.CruiseAltitudeFt = f.CruiseFt
	}
	return strip
}
