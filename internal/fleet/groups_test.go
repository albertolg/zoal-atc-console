package fleet

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

// flownBy is a pilot somewhere.
func flownBy(flight string, at motion.Point) realPilot {
	return realPilot{Flight: flight, Position: at}
}

// Every console has to call a group by the same name, whoever asks and in whatever
// order the pilots are read.
func TestEveryConsoleNamesTheGroupsAlike(t *testing.T) {
	pilots := []realPilot{flownBy("c", miami), flownBy("b", burbank), flownBy("a", losAngeles), flownBy("c", toronto)}
	backwards := []realPilot{pilots[3], pilots[2], pilots[1], pilots[0]}
	for _, seen := range [][]realPilot{pilots, backwards} {
		d := divide(seen, nil, nil)
		assert.Equal(t, []string{"a", "c"}, d.groups())
		assert.ElementsMatch(t, []string{"a", "b"}, d.members("a"))
		assert.Equal(t, []string{"c"}, d.members("c"), "a pilot and the field ahead of them are one group")
	}
	assert.Equal(t, []string{nobody}, divide(nil, nil, nil).groups(), "what an operator boarded is flown with no pilot at all")
}

// A group keeps its name while any of its pilots is left: under another its aircraft
// would change consoles because one pilot went home.
func TestAGroupKeepsItsNameWhileAnyOfItsPilotsIsLeft(t *testing.T) {
	was := map[string]string{"a": "a", "b": "a", "c": "a", "m": "m"}
	assert.Equal(t, []string{"a"}, divide([]realPilot{flownBy("b", denver), flownBy("c", denver)}, was, nil).groups(), "its first pilot left")

	// The one who leaves is the one who changes groups, though the name was theirs.
	parted := divide([]realPilot{flownBy("a", miami), flownBy("b", denver), flownBy("c", denver)}, was, nil)
	assert.Equal(t, []string{"a", "a~"}, parted.groups())
	assert.Equal(t, []string{"b", "c"}, parted.members("a"))
	assert.Equal(t, []string{"a"}, parted.members("a~"))

	joined := divide([]realPilot{flownBy("m", denver), flownBy("b", denver)}, was, nil)
	assert.Equal(t, []string{"a"}, joined.groups(), "two of one pilot each go by the first of their names")
}

// The aircraft of every group but one change consoles when they join. One pilot who
// flies in to a busy field does not take the field's with them, whoever sorts first.
func TestGroupsThatJoinGoByTheLargest(t *testing.T) {
	was := map[string]string{"a": "a", "x": "x", "y": "x", "z": "x"}
	arrives := []realPilot{flownBy("a", denver), flownBy("x", denver), flownBy("y", denver), flownBy("z", denver)}
	d := divide(arrives, was, nil)
	assert.Equal(t, []string{"x"}, d.groups())
	assert.Len(t, d.members("x"), 4)

	leaves := divide([]realPilot{flownBy("a", miami), arrives[1], arrives[2], arrives[3]},
		map[string]string{"a": "x", "x": "x", "y": "x", "z": "x"}, nil)
	assert.Equal(t, []string{"a", "x"}, leaves.groups())
	assert.Equal(t, []string{"a"}, leaves.members("a"))
}

// Two pilots near the line between one group and two do not part and join with every
// mile.
func TestAGroupPartsFurtherOutThanItJoins(t *testing.T) {
	between := func(miles float64) []realPilot {
		return []realPilot{flownBy("a", denver), flownBy("b", motion.Destination(denver, 90, miles))}
	}
	together, apart := map[string]string{"a": "a", "b": "a"}, map[string]string{"a": "a", "b": "b"}
	assert.Len(t, divide(between(sharedNM-1), apart, nil).groups(), 1)
	assert.Len(t, divide(between(sharedNM+5), apart, nil).groups(), 2)
	assert.Len(t, divide(between(sharedNM+5), together, nil).groups(), 1)
	assert.Len(t, divide(between(partedNM+1), together, nil).groups(), 2)
}

// An aircraft changes groups once it is clearly nearer another's pilot, and everything
// on the ground at one field is in one group: two consoles flying the taxis of one
// field would drive them through each other.
func TestAnAircraftBelongsToTheGroupItIsNear(t *testing.T) {
	east := motion.Destination(denver, 90, 100)
	d := divide([]realPilot{flownBy("a", denver), flownBy("b", east)}, nil, nil)
	at := func(miles float64) motion.Point { return motion.Destination(denver, 90, miles) }
	for _, c := range []struct {
		name string
		is   whereabouts
		want string
	}{
		{"new, nearer one", whereabouts{At: at(49)}, "a"},
		{"new, nearer the other", whereabouts{At: at(51)}, "b"},
		{"just past the middle", whereabouts{At: at(52), Group: "a"}, "a"},
		{"clearly past it", whereabouts{At: at(53), Group: "a"}, "b"},
		{"its group is no more", whereabouts{At: at(51), Group: "gone"}, "b"},
		{"on the ground at a field nobody has", whereabouts{At: at(51), Field: "KNEW", Group: "a"}, "b"},
	} {
		assert.Equal(t, c.want, d.belongs(&c.is), c.name)
	}
	d.fields = map[string]string{"KMID": "a"}
	for _, before := range []string{"a", "b", ""} {
		assert.Equal(t, "a", d.belongs(&whereabouts{At: at(51), Field: "KMID", Group: before}), "its field is a's, whoever brought it in")
	}
	assert.Equal(t, nobody, divide(nil, nil, nil).belongs(&whereabouts{At: denver, Group: "a"}))
}
