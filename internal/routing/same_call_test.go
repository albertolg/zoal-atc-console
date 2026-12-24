package routing_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// Out of Seville Approach and Departure both offered "Check in" on 128.5, and
// the cockpit drew one button for the two (#1256). The press is the seat being
// called's, under that seat's own key.
func TestACallBothSeatsOfferedIsTheCallingSeats(t *testing.T) {
	approach := contract.Menu{Items: []contract.MenuItem{
		{Key: "check_in", Label: "Check in", Sentence: "Seville Approach, MML101, 200 feet"},
		{Key: "radio_check", Label: "Radio check"},
	}}
	departure := contract.Menu{Items: []contract.MenuItem{
		{Key: "departure_check_in", Label: "Check in", Sentence: "Seville Departure, MML101, passing 200"},
	}}
	key, same := routing.SameCall(approach, departure, "check_in")
	assert.True(t, same)
	assert.Equal(t, "departure_check_in", key)
}

// After landing on a tower working ground control, "Taxi to the gate" is only
// Ground's: the press stays Ground's whoever has the aircraft.
func TestACallOnlyOneSeatOfferedStaysItsOwn(t *testing.T) {
	ground := contract.Menu{Items: []contract.MenuItem{{Key: "taxi_in", Label: "Taxi to the gate"}}}
	tower := contract.Menu{Items: []contract.MenuItem{{Key: "clear_of_runway", Label: "Clear of the runway"}}}
	_, same := routing.SameCall(ground, tower, "taxi_in")
	assert.False(t, same)
	_, same = routing.SameCall(ground, tower, "not_offered")
	assert.False(t, same, "a key the menu no longer offers is nobody's")
}

// One button of options for both seats: the option under the same labels.
func TestAnOptionBothSeatsOfferedIsTheCallingSeats(t *testing.T) {
	pressed := contract.Menu{Items: []contract.MenuItem{{Label: "Request level", Options: []contract.MenuItem{
		{Key: "a_fl240", Label: "FL240"}, {Key: "a_fl260", Label: "FL260"},
	}}}}
	calling := contract.Menu{Items: []contract.MenuItem{{Label: "Request level", Options: []contract.MenuItem{
		{Key: "d_fl260", Label: "FL260"},
	}}}}
	key, same := routing.SameCall(pressed, calling, "a_fl260")
	assert.True(t, same)
	assert.Equal(t, "d_fl260", key)
	_, same = routing.SameCall(pressed, calling, "a_fl240")
	assert.False(t, same, "an option only one seat offers stays its own")
}
