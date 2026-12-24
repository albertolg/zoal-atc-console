package contract

// TurnObserved is the record of one pilot transmission as a seat read it.
type TurnObserved struct {
	Intent         string `json:"intent"`
	JudgementIssue string `json:"judgementIssue,omitempty"`
	// Also is everything else this transmission turned out to be. Only one act
	// is answered per turn; the rest are recorded rather than dropped, because
	// a controller that hears two things and writes down one has no way to
	// answer the second later.
	Also []string `json:"also,omitempty"`
}

// Observed is the record of a transmission heard, or of one the judgement
// failed on. A judgement that failed read nothing: its act is the seat's
// unknown, and why it failed is recorded beside it.
func (h *Heard[I]) Observed(unknown I, failed error) TurnObserved {
	if failed != nil {
		return TurnObserved{Intent: string(unknown), JudgementIssue: failed.Error()}
	}
	act := h.Primary(unknown)
	return TurnObserved{Intent: string(act.Intent), Also: h.Also()}
}
