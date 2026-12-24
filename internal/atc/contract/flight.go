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
	// It exists because those are minutes apart and a controller was answering
	// the wrong one. Transcription and a language model take seconds on a long
	// transmission, and a deadline that starts when a controller speaks and is
	// tested when the console finishes thinking spends the console's own
	// latency out of the pilot's allowance. A pilot who read a taxi
	// instruction back twelve seconds into a twenty-six second window was
	// reminded to read it back at fourteen, because their answer was still
	// being transcribed.
	//
	// A count rather than a timestamp, and compared rather than measured: the
	// question is whether the aircraft has transmitted since the turn this
	// role last worked, and a clock cannot answer it. "The pilot spoke after I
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
