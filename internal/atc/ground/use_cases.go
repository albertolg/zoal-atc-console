package ground

// UseCaseStatus says what a pilot can rely on today. "Partial" is deliberately
// different from "implemented": the controller has a useful branch, but one or
// more findings still limit the authority or evidence behind it.
type UseCaseStatus string

const (
	StatusImplemented UseCaseStatus = "implemented"
	StatusPartial     UseCaseStatus = "partial"
	StatusMissing     UseCaseStatus = "missing"
	StatusDeferred    UseCaseStatus = "deferred"
)

// InAcceptance reports whether this use case has a production path whose
// language boundary can be exercised now. Missing and deferred cases join the
// corpus in the milestone that supplies their deterministic policy.
func (s UseCaseStatus) InAcceptance() bool {
	return s == StatusImplemented || s == StatusPartial
}

// UseCase is Ground's executable implementation inventory. The shared runtime
// never switches on these IDs; they exist so a gap in controller behavior is
// visible before a pilot discovers it.
type UseCase struct {
	ID          string
	Description string
	Status      UseCaseStatus
	// Findings names the entries in docs/ground.md this case answers or admits
	// it does not yet answer.
	Findings []string
	// Milestone is the document milestone that closes the remaining gap, or
	// "deferred" for work deliberately outside the first FAA profile.
	Milestone string
	// Spoken marks a path that begins with pilot speech and therefore needs an
	// utterance in the real-model acceptance corpus once the path exists.
	Spoken bool
	// Note states the exact boundary. Partial, missing and deferred entries must
	// never leave the limitation implicit.
	Note string
}

const deferred = "deferred"

var useCases = []UseCase{
	{
		ID: "GND-PROFILE-001", Description: "FAA movement-area acceptance profile and synthetic facilities",
		Status: StatusImplemented, Findings: []string{"G10", "G13", "G23", "G27"}, Milestone: "M-G0",
		Note: "The profile uses FAA duties without attaching invented local procedures to a real airport. " +
			"Facility exceptions are explicit facts and unknown facts never create authority.",
	},
	{
		ID: "GND-ACCEPT-001", Description: "production Ground prompt, parser, confidence gate and policy exercised against the configured model",
		Status: StatusImplemented, Findings: []string{"G21"}, Milestone: "M-G0",
		Note: "The tagged suite covers the language paths that exist now; each later milestone adds its spoken cases before extending the prompt.",
	},

	// Establishing and understanding communications.
	{
		ID: "GND-RADIO-001", Description: "radio check on the staffed Ground frequency", Spoken: true,
		Status: StatusImplemented, Findings: []string{"G20"}, Milestone: "M-G1",
		Note: "Ground makes only the binary readable/unreadable claim supported by transcript confidence; it does not invent a one-to-five signal report.",
	},
	{
		ID: "GND-CONTACT-001", Description: "initial contact answered and recorded", Spoken: true,
		Status: StatusPartial, Findings: []string{"G20"}, Milestone: "M-G1",
		Note: "The session flight supplies the address and stated identities are extracted; opening contact itself creates no authority, while explicit session correlation remains outside Ground.",
	},
	{
		ID: "GND-LANG-001", Description: "failed, malformed or low-confidence judgement becomes say again", Spoken: true,
		Status: StatusImplemented,
		Note: "No keyword fallback or model-selected movement authority exists. Three doubts and " +
			"all three are say again, correctly: a provider that did not answer, an answer that " +
			"could not be read, and a reading the model was not sure of. A confident unknown is " +
			"not one of them and no longer shares this branch — see GND-LANG-009.",
	},
	{
		ID: "GND-LANG-009", Description: "a transmission this controller understood and cannot classify", Spoken: true,
		Status: StatusImplemented, Findings: []string{"G36"}, Milestone: "M-G1",
		Note: "The one case where say again is false rather than merely unhelpful: the words " +
			"arrived and the request is on no procedural list, and telling the pilot otherwise " +
			"sends them round the loop again. The pilot is stood by and answered on a second " +
			"activation, because the answering call reasons and takes tens of seconds where a " +
			"judge takes under three. It reports facts this position already holds — the runway " +
			"the field is using, the route and hold short it issued, the crossing it asked Tower " +
			"about, the published Tower and Delivery channels — chosen from an enumeration by " +
			"internal/atc/answer and looked up again here, so no value the model wrote reaches a " +
			"radio. Always an advisory: reporting the runway in use is not clearing anybody onto " +
			"it, and nothing here approves a taxi, a push or a crossing. A question this " +
			"position holds no fact for is said plainly, and every way of not knowing asks for " +
			"the request rather than for the words.",
	},
	{
		ID: "GND-LANG-002", Description: "one transmission carrying several grounded acts", Spoken: true,
		Status: StatusPartial, Findings: []string{"G18", "G22", "G38"}, Milestone: "M-G1",
		Note: "At most three acts are parsed, emergency priority is deterministic, and every unhandled act and its pilot-supplied slots are retained inertly in the turn record. " +
			"The machinery is complete; what is partial is the model's reading of a badly damaged secondary act — G38 — where a taxi request behind a mayday is lost. The mayday is not.",
	},
	{
		ID: "GND-LANG-003", Description: "questions, acknowledgements, inability and partially collected requests", Spoken: true,
		Status: StatusPartial, Findings: []string{"G18"}, Milestone: "M-G4",
		Note: "Ground retains pilot-supplied position and destination for five minutes, answers from issued instructions, leaves acknowledgements silent, and records inability without changing authority. Alternative-route negotiation and wrong-role redirects depend on the M-G4 operating boundary and route facts.",
	},
	{
		ID: "GND-IDENTITY-001", Description: "spoken callsign evidence, similar callsigns and cross-readback protection", Spoken: true,
		Status: StatusPartial, Findings: []string{"G20", "G52", "G59"}, Milestone: "M-G1",
		Note: "An explicit mismatch fences taxi, crossing, progressive, readback and hold reports; facility-wide similar-callsign warning and explicit session correlation remain missing.",
	},
	{
		ID: "GND-EMERGENCY-001", Description: "emergency, urgency, abnormal and priority movement handling", Spoken: true,
		Status: StatusPartial, Findings: []string{"G22"}, Milestone: "M-G1",
		Note: "Distress and urgency preempt routine own-flight acts, are acknowledged, and suppress reminders; facility-wide traffic priority, affected-position coordination and recovery remain missing.",
	},

	// Taxi routes and their lifecycle.
	{
		ID: "GND-TAXI-008", Description: "a departure that named nowhere is assigned the runway in use",
		Status: StatusPartial, Findings: []string{"G29", "G30"}, Milestone: "M-G4", Spoken: true,
		Note: "A request that names no place falls back to the field's runway in use, and a place this field does not have is still asked about. " +
			"A runway the field lacks can still resolve to a stand sharing its number, which is G30 and is not fixed.",
	},
	{
		ID: "GND-LANG-004", Description: "a malformed model document loses the transmission it described",
		Status: StatusMissing, Findings: []string{"G31"}, Milestone: "M-G1",
		Note: "Invalid model output correctly becomes say-again, but a malformed secondary act discards a well-formed primary one; seen live losing a hold-short report.",
	},
	{
		ID: "GND-TAXI-001", Description: "outbound taxi instruction to the assigned departure runway", Spoken: true,
		Status: StatusPartial, Findings: []string{"G5", "G6", "G7", "G10"}, Milestone: "M-G4",
		Note: "The route is graph-valid, but operational restrictions, ambiguity and the movement-area boundary are not yet represented.",
	},
	{
		ID: "GND-TAXI-002", Description: "inbound taxi instruction toward parking or a ramp boundary", Spoken: true,
		Status: StatusPartial, Findings: []string{"G6", "G7", "G10", "G55"}, Milestone: "M-G4",
		Note: "Ground can route to a parking node even though the current graph does not identify where its movement-area authority ends.",
	},
	{
		ID: "GND-TAXI-003", Description: "route holds at the first runway encountered and handles later runways sequentially", Spoken: true,
		Status: StatusPartial, Findings: []string{"G3", "G4", "G24"}, Milestone: "M-G3",
		Note: "The crossing point, operation type, completion and withdrawal transaction are incomplete.",
	},
	{
		ID: "GND-TAXI-004", Description: "pilot-requested progressive taxi from observed position", Spoken: true,
		Status: StatusPartial, Findings: []string{"G9", "G14", "G33"}, Milestone: "M-G5",
		Note: "Controller-initiated progressive taxi and low-visibility procedure are absent. " +
			"A step along a segment the field never named is spoken with an empty taxiway, which is G33 and is not fixed.",
	},
	{
		ID: "GND-TAXI-005", Description: "stop, amend, cancel, reroute, expedite and recover a taxi operation", Spoken: true,
		Status: StatusMissing, Findings: []string{"G9"}, Milestone: "M-G4",
		Note: "A new instruction cannot yet atomically replace the old route and its effects.",
	},
	{
		ID: "GND-TAXI-009", Description: "an aircraft off its route is stopped short of a runway, or given a route from where it is", Spoken: true,
		Status: StatusImplemented, Findings: []string{"G9"}, Milestone: "M-G4",
		Note: "G92 has the design and the measurements. Silent on ramps and unnamed pavement, where the pilot picks the way. A pilot who says so themselves is given the same route without the reason.",
	},
	{
		ID: "GND-TAXI-006", Description: "route avoids current closures, construction, restrictions and unsafe conditions",
		Status: StatusMissing, Findings: []string{"G6", "G16"}, Milestone: "M-G4",
		Note: "The current surface fact contains connectivity only.",
	},
	{
		ID: "GND-TAXI-007", Description: "zero, one or many place and route candidates resolved without array-order choice",
		Status: StatusMissing, Findings: []string{"G7"}, Milestone: "M-G4",
		Note: "Duplicate names and equivalent holds can currently be selected by source order.",
	},
	{
		ID: "GND-RAMP-001", Description: "pushback approved off a stand, held for traffic and reserved pavement", Spoken: true,
		Status: StatusPartial, Findings: []string{"G10"}, Milestone: "M-G4",
		Note: "A pushback is its own request, never a taxi route. With no ramp position published to hand it to, Ground approves it (#1068): " +
			"back along the lead-in, nose toward the route to the runway in use, said as the tail direction, with its pavement reserved like a taxi's. " +
			"Traffic on that pavement or moving near the junction holds it, and it is approved unasked when it clears. " +
			"Ramp control, tows and deicing remain unmodelled.",
	},

	{
		ID: "GND-REFER-001", Description: "a clearance asked of Ground is referred to Clearance Delivery by name and channel", Spoken: true,
		Status: StatusImplemented, Findings: []string{"G48"}, Milestone: "M-G1",
		Note: "Ground does not issue clearances. A request for one is its own intent and is answered \"contact Clearance Delivery\" " +
			"with the field's published channel; a field that publishes no Delivery position has nowhere to send the pilot, and the " +
			"request is worked as anything else this position has no act for.",
	},

	// Traffic, evidence and shared movement authority.
	{
		ID: "GND-TRAFFIC-001", Description: "sequence known traffic with follow, hold, give-way or traffic information",
		Status: StatusPartial, Findings: []string{"G2", "G46", "G47", "G50", "G56", "G57", "G58"}, Milestone: "M-G2",
		Note: "Three answers now, which is one more than there were and the missing one was the ordinary " +
			"case. A target on the planned route this position cannot name, cannot place any more, or that " +
			"is not an aeroplane holds the aircraft with a traffic advisory. An identified aircraft coming " +
			"the other way down the same pavement holds it too — two aeroplanes nose to nose was the first " +
			"thing in G2's list and produced nothing at all. An identified aircraft going the same way is a " +
			"queue, and the taxi goes out behind it with a follow (FAA 3-7-1), described by type where there " +
			"is one and by callsign otherwise, because the type is what a pilot can see. One this console " +
			"can name neither way holds instead: a pilot told to follow something unnameable has nothing to " +
			"look for. A follow confers no runway authority and the hold short is still said (3-7-2). " +
			"Direction is only asked of a target that is moving, because a ground track means nothing " +
			"otherwise, and a stopped aeroplane ahead is one to taxi up behind. " +
			"Give-way, sequencing more than one aircraft, and the crossing point (G3) are still absent.\n\n" +
			"G46: the follow covers the queue Ground can see when it speaks, not one that forms afterwards. " +
			"An aircraft already taxiing that closes within 120 m of traffic on the ground ahead is now " +
			"stopped — \"hold position, A339 ahead\" — and told to continue once the gap passes 250 m. " +
			"G47: not once Tower has the aircraft, handed over or lent to cross; the release is Tower's to give. " +
			"G50: where the traffic is, is said as a place a pilot can find — a name, a runway, or the one taxiway it lies on — and never as the diagram's node key.",
	},
	{
		ID: "GND-AUTHORITY-001", Description: "atomically acquire, amend and release nonconflicting surface movement authority",
		Status: StatusPartial, Findings: []string{"G8"}, Milestone: "M-G2",
		Note: "A route's pavement is taken as directed conflict zones before the instruction is spoken, all of it or none, and given back as the aircraft is seen past it. " +
			"Amendment for a route already under way is not implemented: a new instruction replaces the old authority wholesale rather than editing it.",
	},
	{
		ID: "GND-TRACK-001", Description: "reason from per-track age, motion, source, quality, identity and picture health",
		Status: StatusPartial, Findings: []string{"G12"}, Milestone: "M-G2",
		Note: "Tracks carry observation time, motion, source, accuracy, actor and identification, and an unavailable or impaired picture is distinguishable from an empty surface. " +
			"Ground reads identity and age; it does not yet vary its decisions on picture health, and a degraded feed neither stops a taxi nor is said to a pilot.",
	},
	{
		ID: "GND-ACTOR-001", Description: "observed vehicles, personnel, tows and unsupported aircraft constrain participant taxi",
		Status: StatusMissing, Findings: []string{"G2", "G13"}, Milestone: "M-G2",
		Note: "Observed non-aircraft actors need identity-neutral track evidence before they can block a route.",
	},
	{
		ID: "GND-ACTOR-002", Description: "issue movement instructions directly to vehicles, personnel, tows, helicopters and powered lift",
		Status: StatusDeferred, Findings: []string{"G13", "G17"}, Milestone: deferred,
		Note: "The first FAA profile controls connected fixed-wing aircraft using wheeled taxi. Other actors remain observed constraints and receive no invented authority.",
	},
	{
		ID: "GND-HAZARD-001", Description: "protect fixed-wing taxi from jet blast, prop wash, rotor wash and abnormal power",
		Status: StatusMissing, Findings: []string{"G17"}, Milestone: "M-G6",
		Note: "Aircraft dimensions, operating mode and the required pavement geometry are not available yet.",
	},
	{
		ID: "GND-STATION-001", Description: "arbitrate emergency and routine transmissions across all flights sharing the position",
		Status: StatusPartial, Findings: []string{"G22", "G27"}, Milestone: "M-G2",
		Note: "Everything bound for one position's frequency takes its turn on it under a fenced station lease, safety alerts and emergencies first and ordinary work in the order the pilots called. " +
			"Policy itself is not serialised: two consoles still decide two flights at one station at once, and what keeps those decisions compatible is the fenced authority behind each shared thing rather than the station. " +
			"Frequency occupancy, blocked and stepped-on calls, and similar-callsign context across flights remain absent.",
	},

	// Runway boundaries, crossings and transfer.
	{
		ID: "GND-BOUNDARY-001", Description: "arrival and stop at a runway hold point advances the operation without pilot magic words",
		Status: StatusPartial, Findings: []string{"G1", "G53"}, Milestone: "M-G3",
		Note: "Stopping at the hold short of the runway Ground taxied the aircraft to hands it to Tower without the pilot calling. " +
			"Every other boundary event still needs the pilot to say it: leaving a hold short after a crossing, arriving at a gate, and reporting a runway vacated.",
	},
	{
		ID: "GND-MON-001", Description: "runway-incursion monitoring against actual hold and protected-area geometry",
		Status: StatusPartial, Findings: []string{"G11"}, Milestone: "M-G5",
		Note: "The present monitor is an ownship-only centerline-distance heuristic.",
	},
	{
		ID: "GND-CROSS-001", Description: "a runway in the way of a taxi is handed to Tower, not coordinated", Spoken: true,
		Status: StatusImplemented, Findings: []string{"G3", "G4", "G23", "G24", "G25", "G37", "G39", "G54"}, Milestone: "M-G3",
		Note: "Ground owns no pavement and no longer speaks for the position that does. At a hold line that is " +
			"not the taxi destination the aeroplane is offered to Tower with purpose \"crossing\", Tower clears it " +
			"across on its own frequency in its own words, and hands it back with the taxi unfinished. An offer is " +
			"answered even where this position still believes it transferred the aeroplane for departure (G39): " +
			"the two cannot both be true, the offer is the newer fact, and refusing it deadlocks an aircraft at a " +
			"hold line with nothing able to release it. What this " +
			"replaces is a round trip that put one clearance in two controllers' hands: Ground asked, Tower " +
			"answered Ground, Ground spoke — and a live aircraft sat at a hold line because the answer arrived on " +
			"a coordination Ground could not transmit from. The crossing point and the operation type are still " +
			"absent: a crossing says which runway and not where on it.",
	},
	{
		ID: "GND-CROSS-002", Description: "an aircraft handed back that this position was not expecting",
		Status: StatusImplemented, Findings: []string{"G3", "G25", "G37"}, Milestone: "M-G3",
		Note: "A hand-back is acted on only for the runway this position actually lent out, so one naming another " +
			"runway, or arriving for an aeroplane that was never away, starts no taxi. It is the same rule the " +
			"crossing answer used to need and a narrower one: there is no request to match any more, only an " +
			"aircraft this position is or is not expecting back.",
	},
	{
		ID: "GND-CROSS-003", Description: "the taxi picks up where the crossing interrupted it",
		Status: StatusImplemented, Findings: []string{"G37"}, Milestone: "M-G3",
		Note: "The destination and the route are unchanged; what is said is the remainder and where it stops next, " +
			"which is another runway at a field with two on one taxiway. It is \"continue taxi\" rather than " +
			"\"taxi to\", because the pilot already has this instruction and read it back. An emergency while the " +
			"offer is outstanding withdraws it, so an acceptance arriving afterwards does not send somebody in " +
			"trouble to another frequency.",
	},
	{
		ID: "GND-HANDOFF-001", Description: "accepted and delivery-safe transfer to the correct Tower position", Spoken: true,
		Status: StatusPartial, Findings: []string{"G1", "G23", "G24", "G39", "G40", "G41", "G42", "G43", "G44", "G45", "G60"}, Milestone: "M-G3",
		Note: "Ground offers the aircraft to Tower and says nothing until Tower has taken it, so a transfer of " +
			"communications follows the receiving controller having the aircraft rather than preceding it. " +
			"A refusal leaves the aeroplane at the hold short and tells the pilot nothing, because they were never " +
			"told they were going anywhere. The wait is bounded: a facility hosting no Tower sends the aircraft " +
			"rather than parking it at the line, which is a degradation to the old behaviour rather than to silence. " +
			"What is still missing is the receiving controller's own check-in completing the transfer.\n\n" +
			"G39, from the cockpit: the transfer now ends. Issuing a taxi is this position taking the aircraft, so " +
			"it clears every field about having given it away — a departure that was transferred and then taxied " +
			"again carried \"Ground is finished with this aeroplane\" for the rest of the session, and every later " +
			"crossing offer Tower accepted was dropped on the strength of it. Migration clears it too where a taxi " +
			"is unfinished, because an aircraft mid-taxi has not been transferred to anybody whatever the stored " +
			"state said; one with no taxi keeps it rather than having an answer invented for it. It is G34's " +
			"lesson inside one flight instead of across two: a reset that names the fields it clears misses the " +
			"one nobody thought of.\n\n" +
			"G40, from the cockpit: a taxi across a runway carries two runways, and arriving at the one " +
			"at the end used to hand the aircraft to nobody. Both the pilot's report and this position's " +
			"own eyes compared the aeroplane against the hold short alone, so the branch that gives an " +
			"aircraft at its destination runway to Tower was unreachable for every taxi with a runway in " +
			"the way of it. A live aircraft sat at the threshold of 05, reported it, was told \"roger\", " +
			"and tuned Tower itself. Both halves are fixed together because answering differently " +
			"depending on which came first would be two controllers. What is still carried is the hold " +
			"short the aircraft is past: retiring it means deciding what a busted hold short becomes, " +
			"which is the safety alert's question rather than the handoff's.",
	},
	{
		ID: "GND-INTERSECTION-001", Description: "intersection departure identity, remaining length and Tower notification",
		Status: StatusPartial, Findings: []string{"G5", "G65"}, Milestone: "M-G3",
		Note: "A full-length departure is the default and an intersection is given only when the pilot " +
			"asks for one, routed to that taxiway's hold and said as \"runway one five left at Kilo\". " +
			"The handoff carries it to Tower, which clears the takeoff from it (T36). Remaining length " +
			"is not offered.",
	},

	// Readback, effects and lifecycle.
	{
		ID: "GND-READBACK-001", Description: "exact taxi and crossing readback with callsign and every required element", Spoken: true,
		Status: StatusPartial, Findings: []string{"G19", "G20", "G32", "G49", "G51"}, Milestone: "M-G1",
		Note: "All currently modeled required elements are exact and every supplied route or destination is checked; crossing-point and explicit flight-session evidence remain unmodeled. " +
			"The route compared is now only the taxiways Ground actually said: a segment the field never named is no longer a leg, so a correct readback of the spoken route is no longer refused forever (G32). " +
			"A hold for traffic is read back and checked like any other instruction: correct needs no answer, anything else hears the hold again (G49). " +
			"The callsign after a hold short is not part of it; that verdict was the shared check's, and is fixed there (G51).",
	},
	{
		ID: "GND-READBACK-002", Description: "bounded reminder and correction fenced to the instruction transaction",
		Status: StatusPartial, Findings: []string{"G25", "G28"}, Milestone: "M-G1",
		Note: "Taxi and crossing reminders, corrections, cancellation and late callbacks use the exact transmission transaction, " +
			"and the window to answer starts when the aircraft has the transmission and allows for how long the words take to say. " +
			"That allowance is estimated from the text: nothing in the shipped protocol reports when speech finished playing in the cockpit.",
	},
	{
		ID: "GND-DELIVERY-001", Description: "failed delivery compensates every stateful Ground effect exactly once",
		Status: StatusPartial, Findings: []string{"G24"}, Milestone: "M-G7",
		Note: "Original taxi and crossing instructions compensate; handoff and other stateful effects do not.",
	},
	{
		ID: "GND-TIMER-001", Description: "timers and coordination fenced by transaction and session identity",
		Status: StatusPartial, Findings: []string{"G25", "G26", "G35"}, Milestone: "M-G7",
		Note: "Taxi, crossing-readback and crossing-wait timer IDs participate in policy matching; flight-session identity and coordination-response request identity remain absent. " +
			"G35 is a different problem with the same timers and was not Ground's alone: the readback " +
			"window is measured against when the pilot spoke and was tested against when the console " +
			"finished transcribing and judging them, so a reminder fired at a pilot who had already " +
			"answered, in every role. A deadline now carries the turn count it was armed at and stands " +
			"down for a transmission still between captured and understood, restarting its clock and " +
			"spending no reminder.",
	},
	{
		ID: "GND-SESSION-001", Description: "end, replace or safely resume Ground state for one explicit flight session",
		Status: StatusPartial, Findings: []string{"G26", "G34"}, Milestone: "M-G7",
		Note: "A session that ends discards Ground's state and gives its pavement back, so the next " +
			"journey in the same airframe starts from nothing. State remains keyed to the " +
			"installation-shaped flight identity, and a flight that ends without a session event " +
			"still leaves it standing.\n\n" +
			"G34, from the cockpit: keeping the state was filed as tidiness and was not. A handoff " +
			"completed the previous evening left HandedToTower set, and every acceptance Tower sent " +
			"on the next flight was dropped as \"the aircraft has already gone\" — the pilot reported " +
			"holding short twice, Tower agreed twice, and nobody said \"contact Tower\". The reset " +
			"discards the whole state rather than clearing named fields, because naming them is how " +
			"this happened: the release was written by somebody thinking about pavement, and a " +
			"handoff flag is not pavement.",
	},

	// Airport state and protected areas.
	{
		ID: "GND-CONDITION-001", Description: "current airport conditions constrain routes and are relayed with provenance",
		Status: StatusMissing, Findings: []string{"G16"}, Milestone: "M-G4",
		Note: "No closure, construction, contamination, disabled-aircraft or similar operational condition reaches Ground.",
	},
	{
		ID: "GND-LVP-001", Description: "facility-specific reduced-visibility taxi procedure and degraded-display behavior",
		Status: StatusMissing, Findings: []string{"G11", "G12", "G14"}, Milestone: "M-G5",
		Note: "Visibility and surface-display state do not currently change Ground policy.",
	},
	{
		ID: "GND-PROTECTED-001", Description: "ILS, approach/departure, POFZ and OCS protected-area holds",
		Status: StatusMissing, Findings: []string{"G15"}, Milestone: "M-G5",
		Note: "The surface model contains runway holds only.",
	},
}

func UseCases() []UseCase {
	result := make([]UseCase, len(useCases))
	copy(result, useCases)
	for i := range result {
		result[i].Findings = append([]string(nil), result[i].Findings...)
	}
	return result
}
