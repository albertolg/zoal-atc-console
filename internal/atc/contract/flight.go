package contract

// FlightView is the minimum shared flight record a controller may read. Role-
// private scratch state is carried separately in Turn.State.
type FlightView struct {
	ID                string      `json:"id"`
	Callsign          string      `json:"callsign"`
	Phase             string      `json:"phase,omitempty"`
	ActiveFrequencyHz FrequencyHz `json:"active_frequency_hz"`
	// TurnsCaptured is how many transmissions this console has taken in from
	// the aircraft, counted where the audio is captured rather than where it is
	// understood.
	//
	// Transcription and the language model take seconds, so a deadline that
	// waits for a pilot's answer can come due while that answer is still being
	// processed. Comparing this with the turn a role last worked says whether
	// one is on its way (Input.PilotIsAnswering).
	//
	// It is a count rather than a timestamp because "the pilot spoke after I
	// told them" stays true forever once they have answered.
	TurnsCaptured uint64 `json:"turns_captured,omitempty"`
	// Language is the language the pilot chose to be spoken to in, from the
	// cockpit's hello. Empty is English. A role that has no words in it is
	// handed English instead (contract.Speaker), so a role reads it as the
	// language to speak, never as a request it may have to refuse.
	Language Language `json:"language,omitempty"`
	// Datalink is whether the cockpit takes a clearance by datalink
	// (MenuItem.Datalink). False for a cockpit that never said so.
	Datalink bool `json:"datalink,omitempty"`
}
