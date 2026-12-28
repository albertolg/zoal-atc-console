package contract

import "context"

// RunwaysToAnnounce are the runways a field has turned round to, where this input
// is the change and activation chose this aircraft to announce it through. It
// is the field's runways rather than the aircraft's, because it is said to
// everybody on the frequency. False is nothing to announce.
func RunwaysToAnnounce(ctx context.Context, configuration Configuration, input Input) (FieldRunways, bool) {
	change := input.WorldEvent
	if change == nil || change.Kind != WorldRunwayChanged || !change.Announce ||
		!input.OnFrequency() || configuration == nil {
		return FieldRunways{}, false
	}
	inUse, known, err := configuration.InUse(ctx, input.Station.Facility, RunwayQuery{})
	if err != nil || !known {
		return FieldRunways{}, false
	}
	return inUse.Field(), inUse.Runway != ""
}
