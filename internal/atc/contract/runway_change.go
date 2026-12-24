package contract

import "context"

// RunwayToAnnounce is the runway a field has turned round to, where this input
// is the change and activation chose this aircraft to announce it through
// (#1237). It is the field's runway rather than the aircraft's, because it is
// said to everybody on the frequency. False is nothing to announce.
func RunwayToAnnounce(ctx context.Context, configuration Configuration, input Input) (string, bool) {
	change := input.WorldEvent
	if change == nil || change.Kind != WorldRunwayChanged || !change.Announce ||
		!input.OnFrequency() || configuration == nil {
		return "", false
	}
	inUse, known, err := configuration.InUse(ctx, input.Station.Facility, RunwayQuery{})
	if err != nil || !known {
		return "", false
	}
	return inUse.Runway, inUse.Runway != ""
}
