package motion

// The exterior lights a crew has on, by phase, as an airline flies them
// (FAA AC 120-74B, "Exterior Lighting"): beacon from push-back until the
// engines are off at the stand; taxi light while taxiing; strobes from
// entering the runway until vacating it, and in the air; landing lights
// cleared for take-off and below ten thousand feet; the taxi light, on the
// nose gear, on while it is down. Navigation lights are always on.

// LandingLightsBelowFt is the altitude below which the landing lights are on.
const LandingLightsBelowFt = 10000.0

// light switches the aircraft's lights for its phase. Unlike the dressing,
// a switch is a step.
func (f *Flight) light() {
	s := &f.State
	arrived := f.now.Landed && f.now.AtStand && (f.Phase == PhaseStopped || f.Phase == PhaseParked)
	onRunway := f.now.LiningUp || f.Phase == PhaseLinedUp || f.Phase == PhaseTakeoff || f.Phase == PhaseRollout
	low := s.AltitudeFt < LandingLightsBelowFt

	s.Beacon = f.Phase != PhaseParked && !arrived
	s.Strobe = !s.OnGround || onRunway
	switch {
	case s.OnGround:
		s.TaxiLight = f.Phase == PhaseTaxiing || onRunway
		s.LandingLights = f.Phase == PhaseTakeoff || f.Phase == PhaseRollout
	default:
		s.TaxiLight = s.Gear > 0
		s.LandingLights = low
	}
}
