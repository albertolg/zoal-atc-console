package contract

import (
	"math"
	"time"
)

// Keeping one alert for the ground to one saying.
//
// It is said once, until the aircraft is clear of the ground again, and once
// more where the cockpit reports it never played. What it says and what it
// tells the aircraft to do are the role's.

// TerrainAlert is the alert this aircraft was given and has not yet flown clear
// of.
type TerrainAlert struct {
	// ID is the transmission, and At when it was decided.
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Attempts is how often it has been sent. One that never played in the
	// cockpit is Unheard, and is said once more.
	Attempts int  `json:"attempts"`
	Unheard  bool `json:"unheard,omitempty"`
	// Answered is the pilot having spoken after it.
	Answered bool `json:"answered,omitempty"`
}

// TerrainAlerted is an alert and why it was due.
type TerrainAlerted struct {
	Alert TerrainAlert `json:"alert"`
	// What was predicted, so an operator can see why it was said.
	InSeconds int `json:"inSeconds"`
	AboveFt   int `json:"aboveFt"`
	GroundFt  int `json:"groundFt"`
}

// StandingTerrainAlert is the alert that still stands after a look. One the
// aircraft has flown clear of is ended, recorded under the role's own event
// name, and none stands.
func (r *Recorder) StandingTerrainAlert(clearedKind string, standing *TerrainAlert, found TerrainFound) *TerrainAlert {
	if standing == nil || found.Verdict != TerrainClear {
		return standing
	}
	r.Add(clearedKind, struct{}{})
	return nil
}

// Next is the alert a look calls for, and whether one is due. It is called on
// the alert that stands, nil for none: one that stands is due again only where
// it was never heard, until it has been sent maxAttempts times.
func (a *TerrainAlert) Next(input Input, found TerrainFound, maxAttempts int) (TerrainAlerted, bool) {
	if found.Verdict != TerrainUnsafe || (a != nil && !(a.Unheard && a.Attempts < maxAttempts)) {
		return TerrainAlerted{}, false
	}
	alerted := TerrainAlerted{
		Alert:     TerrainAlert{ID: input.TransmissionID(), At: input.Since(), Attempts: 1},
		InSeconds: int(found.After.Seconds()),
		AboveFt:   int(math.Round(found.AboveFt)), GroundFt: int(math.Round(found.GroundFt)),
	}
	if a != nil {
		alerted.Alert.Attempts += a.Attempts
	}
	return alerted, true
}
