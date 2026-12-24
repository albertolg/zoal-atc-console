package answer

import (
	"fmt"
	"strings"
)

// Lookups: facts a position can find out (docs/architecture/lookups.md).
//
// A fact is something the seat holds right now. A lookup is something it can
// find out, the way a controller looks at another display: the weather at an
// airport, the distance to a fix, a facility's frequency. It is a fact that
// takes an argument, and the model names it with the argument filled in —
// "field_weather:CYUL" — the same way it names a fact. Nothing about the
// question changes: the model still chooses what the pilot asked about, and
// the role still looks the value up and says it in its own words. The model
// never sees the value, so it never needs to.
//
// What this package owns is the shape and the check. Every argument comes from
// a closed domain the role declared — an enumeration, or a value the role's
// own Accept recognises, such as an ICAO identifier navdata knows. An argument
// outside it is dropped exactly as an invented key is.

// Lookup is one kind of fact this position can find out.
type Lookup struct {
	// Key is what the model writes before the arguments.
	Key string
	// Detail says what the lookup finds, for the model. Never spoken.
	Detail string
	// Args are the arguments, in the order they are written after the key.
	Args []Arg
}

// Arg is one argument and the domain it is taken from.
type Arg struct {
	// Name is how the prompt describes it: "icao", "service", "point".
	Name string
	// Values is a closed enumeration. Matched without case, and the value
	// returned is the role's own spelling of it.
	Values []string
	// Accept recognises an open value and returns it as the role spells it,
	// or false. Used when Values is empty: an airport, a fix.
	Accept func(string) (string, bool)
}

// Call is one lookup the model chose, with its arguments as the role's domains
// accepted them. Nothing in it was written by the model and not checked.
type Call struct {
	Key  string
	Args []string
}

// String is the call as it is recorded: "facility_frequency:CYOW:tower".
func (c *Call) String() string {
	return strings.Join(append([]string{c.Key}, c.Args...), ":")
}

// catalogue checks what a role offered to look up.
func catalogue(lookups []Lookup, facts map[string]Fact) (map[string]Lookup, error) {
	offered := make(map[string]Lookup, len(lookups))
	for _, lookup := range lookups {
		key := strings.TrimSpace(lookup.Key)
		switch {
		case key == "":
			return nil, fmt.Errorf("answer: a lookup was offered with no key")
		case strings.Contains(key, ":"):
			return nil, fmt.Errorf("answer: lookup %q has a colon in its key", key)
		case len(lookup.Args) == 0:
			return nil, fmt.Errorf("answer: lookup %q takes no argument; offer it as a fact", key)
		}
		if _, already := offered[key]; already {
			return nil, fmt.Errorf("answer: lookup %q was offered twice", key)
		}
		if _, clash := facts[key]; clash {
			return nil, fmt.Errorf("answer: %q is offered as both a fact and a lookup", key)
		}
		for _, arg := range lookup.Args {
			if strings.TrimSpace(arg.Name) == "" {
				return nil, fmt.Errorf("answer: lookup %q has an unnamed argument", key)
			}
			if len(arg.Values) == 0 && arg.Accept == nil {
				return nil, fmt.Errorf("answer: argument %q of %q has no domain", arg.Name, key)
			}
		}
		lookup.Key = key
		offered[key] = lookup
	}
	return offered, nil
}

// call reads one name the model wrote as a lookup, or reports that it is not
// one. Every argument has to be present and inside its domain; a call missing
// one, carrying an extra one, or naming a value outside it is not a call.
func call(name string, offered map[string]Lookup) (Call, bool) {
	parts := strings.Split(strings.TrimSpace(name), ":")
	if len(parts) < 2 {
		return Call{}, false
	}
	lookup, found := lookupNamed(strings.TrimSpace(parts[0]), offered)
	if !found || len(parts)-1 != len(lookup.Args) {
		return Call{}, false
	}
	args := make([]string, 0, len(lookup.Args))
	for i, arg := range lookup.Args {
		value, ok := accepted(arg, strings.TrimSpace(parts[i+1]))
		if !ok {
			return Call{}, false
		}
		args = append(args, value)
	}
	return Call{Key: lookup.Key, Args: args}, true
}

func lookupNamed(name string, offered map[string]Lookup) (Lookup, bool) {
	if lookup, ok := offered[name]; ok {
		return lookup, true
	}
	var found Lookup
	matches := 0
	for key, lookup := range offered {
		if sameKey(key, name) {
			found = lookup
			matches++
		}
	}
	return found, matches == 1
}

func accepted(arg Arg, value string) (string, bool) {
	if value == "" {
		return "", false
	}
	if len(arg.Values) > 0 {
		for _, allowed := range arg.Values {
			if strings.EqualFold(allowed, value) || sameKey(allowed, value) {
				return allowed, true
			}
		}
		return "", false
	}
	return arg.Accept(value)
}

// described is the catalogue as the prompt shows it, in the role's order.
func described(lookups []Lookup) []map[string]string {
	out := make([]map[string]string, 0, len(lookups))
	for _, lookup := range lookups {
		names := make([]string, 0, len(lookup.Args))
		var domains []string
		for _, arg := range lookup.Args {
			names = append(names, arg.Name)
			if len(arg.Values) > 0 {
				domains = append(domains, arg.Name+" is one of "+strings.Join(arg.Values, ", "))
			}
		}
		finds := strings.TrimSpace(lookup.Detail)
		if len(domains) > 0 {
			finds += ". " + strings.Join(domains, "; ")
		}
		out = append(out, map[string]string{
			"key": strings.TrimSpace(lookup.Key), "takes": strings.Join(names, ":"), "finds": finds,
		})
	}
	return out
}

// lookupInstructions is what lookups are, said once and in no role's terms.
const lookupInstructions = `Lookups: this position can also find out facts it does not hold, the way a controller looks at
another display or a chart. Each lookup has a key and takes one or more arguments. To use one, write
it in "facts" as the key followed by its arguments, each after a colon — for example
"field_weather:KJFK", or "facility_frequency:KJFK:tower" for a lookup taking two. Use a lookup only
when the pilot asked for information the facts list does not already hold and the lookup provides it.
An airport is named by its four-letter ICAO identifier: convert a city or airport name to it. A
request to do something is never a lookup, and neither is information no lookup provides.`
