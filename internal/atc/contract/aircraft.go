package contract

// AircraftState is a role-neutral, read-only ownship observation.
type AircraftState struct {
	LatitudeDeg    float64 `json:"latitude_deg"`
	LongitudeDeg   float64 `json:"longitude_deg"`
	AltitudeFtMSL  float64 `json:"altitude_ft_msl"`
	GroundspeedKts float64 `json:"groundspeed_kts"`
	HeadingDeg     float64 `json:"heading_deg"`
	// GroundTrackDeg is the direction the aircraft is moving over the
	// ground, true, as a radar derives it from successive returns: the
	// heading with the wind's drift in it. GroundTrackKnown says there is
	// one; an aircraft just heard from, back after a gap or standing still
	// has none.
	GroundTrackDeg   float64 `json:"ground_track_deg,omitempty"`
	GroundTrackKnown bool    `json:"ground_track_known,omitempty"`
	// VerticalSpeedFpm is the rate of climb the aircraft reports, positive up.
	// Zero where it is level or nothing was reported, as on a Track.
	VerticalSpeedFpm float64 `json:"vertical_speed_fpm,omitempty"`
	OnGround         bool    `json:"on_ground"`
	// SquawkCode is the transponder code the aircraft is actually squawking,
	// as four octal digits in decimal form: 0100 arrives as 100. Zero means the
	// simulator reported none, which is not the same as squawking zero.
	SquawkCode int `json:"squawk_code,omitempty"`
	// IndicatedAirspeedKts is the airspeed the aircraft is flying, which is
	// what a speed limit is written in. Zero means the simulator reported none.
	IndicatedAirspeedKts float64 `json:"indicated_airspeed_kts,omitempty"`
	// AircraftType is the ICAO type designator the simulator reports for this
	// aircraft, which is what its wake turbulence category comes from.
	AircraftType string `json:"aircraft_type,omitempty"`
	// PressureAltitudeFt is the altitude a Mode C transponder reports: the
	// altimeter set to 29.92. PressureAltitudeKnown says the aircraft sent one;
	// zero is a real pressure altitude near sea level on a high-pressure day.
	PressureAltitudeFt    float64 `json:"pressure_altitude_ft,omitempty"`
	PressureAltitudeKnown bool    `json:"pressure_altitude_known,omitempty"`
	// Cockpit is what the aircraft's own instruments are set to. Nil means the
	// client reported none, which is not the same as everything set to zero.
	Cockpit *Cockpit `json:"cockpit,omitempty"`
}

// Cockpit is what the aircraft's instruments are set to, as Mode S Enhanced
// Surveillance downlinks it to a radar display (ICAO Doc 9871): the altitude
// selected on the autopilot, the barometric setting, the selected heading, and
// the transponder's mode. A controller reads them the way it reads the
// squawk: as what the aircraft says, never as what it was told. Each pointer is
// nil where the aircraft did not report it, because a selected altitude of
// zero and no selected altitude are different claims.
type Cockpit struct {
	SelectedAltitudeFt *float64 `json:"selected_altitude_ft,omitempty"`
	BaroSettingInHg    *float64 `json:"baro_setting_inhg,omitempty"`
	SelectedHeadingDeg *float64 `json:"selected_heading_deg,omitempty"`
	// TransponderMode is the simulator's: 0 off, 1 standby, 2 on, 3 altitude,
	// 4 test, 5 ground.
	TransponderMode *int `json:"transponder_mode,omitempty"`
	// The air the aircraft is flying through, as Mode S meteorological
	// downlink reports it: the wind (true, knots) and the outside air
	// temperature. It is what "what are the winds doing up here?" asks.
	WindDirectionDeg *float64 `json:"wind_direction_deg,omitempty"`
	WindSpeedKts     *float64 `json:"wind_speed_kts,omitempty"`
	TemperatureC     *float64 `json:"temperature_c,omitempty"`
}

// ReadoutFt is the altitude a controller compares with an assigned one.
//
// At a flight level that is the Mode C readout as it is, because a flight
// level is a pressure altitude and every aircraft flying one is set to 29.92.
// Below them a controller's display corrects the readout with the local
// altimeter setting, which makes it the aircraft's altitude above sea level.
// Comparing the geometric altitude with a flight level is the mistake this is
// for: at FL380 on a cold day with high pressure an aircraft on standard was
// 37,692 feet above the sea, Center saw it 308 feet low, and asked it to
// verify its altimeter and climb to the level it was at, over and over. An
// aircraft that sends no pressure altitude is read the old way.
func (s *AircraftState) ReadoutFt(atFlightLevel bool) float64 {
	if atFlightLevel && s.PressureAltitudeKnown {
		return s.PressureAltitudeFt
	}
	return s.AltitudeFtMSL
}

// AboveSeaFt is how high above the sea an aircraft will be at a level it is
// assigned, which is what the ground is measured in. It is ReadoutFt the other
// way round: below the flight levels the two are the same, and at one the
// aircraft flies a pressure altitude, which on a day of low pressure or cold air
// is nearer the ground than it reads. The difference is the one this aircraft
// reports where it is now. A day that puts it higher is not counted, because the
// difference there may not be the difference where it is going.
func (s *AircraftState) AboveSeaFt(levelFt float64, atFlightLevel bool) float64 {
	if atFlightLevel && s.PressureAltitudeKnown {
		return levelFt - max(s.PressureAltitudeFt-s.AltitudeFtMSL, 0)
	}
	return levelFt
}
