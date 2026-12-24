package delivery

// UseCase is Delivery's local implementation inventory. The shared runtime
// never switches on these IDs; they exist so a gap in controller behavior is
// visible rather than discovered by a pilot.
type UseCase struct {
	ID          string
	Description string
	Implemented bool
	// Findings names the entries in docs/delivery.md this use case answers, as
	// their identifiers: "D5", "D20". The document is where the evidence, the
	// procedure it cites and the argument live; this is the code's index into
	// it, and a test refuses either side naming something the other does not
	// have.
	//
	// It exists because the two drifted. This list carried none of the audit's
	// findings, called the altimeter implemented when an hour-old observation is
	// dropped in silence, and still said Tower and Departure did not exist
	// months after all seven controllers landed. A gap nobody can see is the one
	// thing this file was written to prevent.
	Findings []string
	// Milestone is the entry in the document's milestone list that closes this,
	// or "deferred" for a use case the document has explicitly put out of scope.
	// Every unimplemented case names one: work that is not scheduled and not
	// deferred is work nobody has decided about.
	Milestone string
	// Spoken marks a use case whose language the real model has to get right.
	// Those are the ones a prewritten judgement cannot prove: a stub returning
	// the right intent or the right slot says nothing about whether the
	// production prompt and the configured model can choose it from what
	// somebody actually said. Each needs at least one utterance in the
	// acceptance corpus, and a test says so.
	//
	// Not every behavior a pilot triggers belongs here. A gate on the
	// transcriber's own confidence, or the words chosen from it, is
	// deterministic policy the model plays no part in — proving those against a
	// real model would only be proving the classification again.
	Spoken bool
	// Note records where a behavior deliberately stops, for the cases where
	// "implemented" alone would overstate what a pilot actually gets.
	Note string
}

// deferred marks a use case the document has put out of scope on purpose,
// rather than one waiting for a milestone.
const deferred = "deferred"

var useCases = []UseCase{
	// Talking to somebody at all.
	{Spoken: true, ID: "DEL-RADIO-001", Description: "radio check answered on the staffed Delivery frequency", Implemented: true},
	{
		ID: "DEL-RADIO-002", Description: "a readability report that reflects the actual capture",
		Implemented: true, Findings: []string{"D22"}, Milestone: "M-D3",
		Note: "Answered from the transcriber's own confidence rather than from a five " +
			"nobody measured. Not a number: the scale runs one to five and this " +
			"console has no instrument for any of them, but it does know whether " +
			"there were words it could read, so it says which. A pilot whose audio " +
			"is poor still gets an answer, because they are exactly who is asking.",
	},
	{Spoken: true, ID: "DEL-CONTACT-001", Description: "initial contact answered and recorded", Implemented: true},

	// Hearing what was said.
	{
		Spoken: true, ID: "DEL-LANG-001", Description: "failed, malformed or low-confidence judgement becomes say again",
		Implemented: true,
		Note: "Three doubts and all three are say again, correctly: a provider that " +
			"did not answer, an answer that could not be read, and a reading the " +
			"model was not sure of. What is not one of them is a confident " +
			"unknown, which shares this branch today and should not. See " +
			"DEL-LANG-009.",
	},
	{
		ID: "DEL-LANG-002", Description: "transcript confidence gates authority, not just model confidence",
		Implemented: true, Findings: []string{"D22"}, Milestone: "M-D3",
		Note: "A transmission the transcriber could barely read cannot issue a " +
			"clearance or accept one back. The floor is measured rather than " +
			"assumed: the only two transmissions this console has had from real " +
			"radio scored 0.823 and 0.817, so a gate anywhere near 0.8 would have " +
			"refused both. It is a floor against unusable audio and not a filter " +
			"against mishearing — six thousandths separated the clean transmission " +
			"from the one that came back saying \"squat\" — and DEL-READBACK-004 is " +
			"where that is caught. An emergency and a radio check are never gated.",
	},
	{
		ID: "DEL-LANG-003", Description: "an authority-bearing slot is grounded in what the pilot actually said",
		Implemented: false, Findings: []string{"D22"}, Milestone: "M-D3",
		Note: "The prompt forbids inventing a value; nothing proves one was not " +
			"invented. A confident hallucinated code, level or identifier is " +
			"indistinguishable from a heard one before it becomes a clearance.",
	},
	{
		Spoken: true, ID: "DEL-LANG-004", Description: "one transmission carrying more than one act",
		Implemented: true, Findings: []string{"D21"}, Milestone: "M-D3",
		Note: "The judge returns an ordered list of acts, bounded at three, and " +
			"deterministic code sorts them by what a controller deals with first " +
			"rather than by what the model listed first — an aircraft in distress has " +
			"the right of way over all other air traffic (2-1-4 a). One act is " +
			"answered and the rest are written down, because a controller that hears " +
			"two things and records one cannot answer the second later. Two requests " +
			"that would each decide which rules the flight leaves under are refused " +
			"rather than ranked. Answering the acts behind the first is M-D4.",
	},
	{
		Spoken: true, ID: "DEL-LANG-005", Description: "a question about the clearance just issued",
		Implemented: true, Findings: []string{"D11"}, Milestone: "M-D4",
		Note: "Answered from what was issued and from nothing else: the frequency, the " +
			"level, the code or the limit, or the whole clearance again in the words " +
			"it went out in. A question about a clearance nobody has been given is " +
			"told there is none, which is not the same as say again. An element this " +
			"controller does not hold is said to be missing rather than invented — " +
			"which is the answer the pilot in the live transcript should have had.",
	},
	{
		Spoken: true, ID: "DEL-LANG-006", Description: "an acknowledgement or report that deserves roger rather than say again",
		Implemented: true, Findings: []string{"D15"}, Milestone: "M-D4",
		Note: "Answered with nothing, which is what a finished exchange sounds like. A " +
			"controller who says something back to \"roger\" has started another one, " +
			"and on a shared frequency that is a transmission somebody else was " +
			"waiting to make. A position report on a delivery frequency is still " +
			"unknown: this is about wanting nothing, not about reporting something.",
	},
	{
		Spoken: true, ID: "DEL-LANG-007", Description: "a request for another role redirected rather than refused",
		Implemented: true, Findings: []string{"D30"}, Milestone: "M-D4",
		Note: "Understanding a request and saying who can grant it is a different thing " +
			"from not understanding it. It approves nothing: pushback, taxi and the " +
			"runway are not Delivery's under any circumstances, and naming Ground is " +
			"not a clearance to move. A field working several Ground positions gets " +
			"the role and no number; a field with none is told this is Delivery only.",
	},
	{
		Spoken: true, ID: "DEL-LANG-009", Description: "a transmission this controller understood and cannot classify",
		Implemented: true, Findings: []string{"D49", "D59", "D60"}, Milestone: "M-D4",
		Note: "The residue of the three above, and the one case where say again is " +
			"not merely unhelpful but false: the model heard the words and what " +
			"they asked is not on this seat's list, and the pilot is told the " +
			"opposite. A confident unknown now has its own branch, and the two " +
			"doubts keep theirs — a reading below the gate and audio the " +
			"transcriber could barely read are still say again, because reasoning " +
			"over a reading nobody trusted produces a confident fiction. " +
			"The pilot is stood by and answered on a second activation, because " +
			"the answering call reasons and takes tens of seconds where a judge " +
			"takes under three. It reports facts this position already holds, " +
			"chosen from an enumeration by internal/atc/answer and looked up " +
			"again here, so no value the model wrote reaches a radio; it is always " +
			"an advisory and never a readback. A question this position holds no " +
			"fact for is said plainly, and every way of not knowing asks for the " +
			"request rather than for the words. The act is off_procedure rather " +
			"than a confident unknown, because measuring it showed unknown " +
			"catching almost none of this: a pilot apologising for a headset " +
			"came back contact and got \"go ahead\", and a weather question came " +
			"back other_role and was sent to Ground, who has no more of an answer.",
	},

	// Who is speaking.
	{
		ID: "DEL-ID-001", Description: "every transmission names the aircraft it is for",
		Implemented: true,
		Note: "Enforced by the runtime for all seven roles, and only when a callsign " +
			"fact exists. See DEL-ID-002 for when it does not.",
	},
	{
		Spoken: true, ID: "DEL-ID-002", Description: "an absent, mismatched or changed callsign fences authority",
		Implemented: true, Findings: []string{"D34"}, Milestone: "M-D3",
		Note: "The model reports the name the pilot used; deterministic policy compares " +
			"it to the flight fact and refuses to issue or accept a clearance while " +
			"the two disagree. It refuses in one direction only — a mismatch stops " +
			"authority, it never reassigns it. Absent is not mismatched, because " +
			"pilots drop their callsign on everything after the first transmission. " +
			"Telephony against designator is not resolved and reads as a mismatch, " +
			"which is the safe direction to be wrong in until there is an airline " +
			"table. A flight the runtime holds no name for is still broadcast an " +
			"unaddressed clearance: that half is runtime's and stays open.",
	},
	{
		ID: "DEL-ID-003", Description: "a retired flight session cannot be resumed by the next one",
		Implemented: true, Findings: []string{"D37", "D57"}, Milestone: "M-D2",
		Note: "FlightID comes from the plugin installation, so reconnecting for a new " +
			"journey loads the same aggregate. Delivery retires its own memory on the " +
			"three things it can see without anybody's help: a different callsign, a " +
			"different filed plan, or nobody having spoken for four hours. A plan that " +
			"merely goes missing is not one of them, because a slow web service must " +
			"not cost a pilot their clearance. This covers everything there is to " +
			"retire today and stops covering it the moment DEL-SQUAWK-002 reserves a " +
			"code facility-wide or DEL-STRIP-001 publishes a strip other roles read.",
	},
	{
		ID: "DEL-ID-004", Description: "a pilot ending the session themselves, from the panel",
		Implemented: true, Findings: []string{"D37"}, Milestone: "M-D2",
		Note: "The one signal in DEL-ID-003 that is not an inference: the other three " +
			"are this controller working out from evidence that the flight changed, " +
			"and this is being told. It arrives as a world change of its own kind, " +
			"carried to every role that has worked the flight, and needs neither a " +
			"clearance in force nor a frequency — a pilot who has finished flying is " +
			"not addressing Delivery, they are closing the aeroplane. The panel " +
			"control shipped in the plugin's v0.6.0.",
	},

	// Collecting the request.
	{
		Spoken: true, ID: "DEL-IFR-003", Description: "a clearance assembled over several transmissions",
		Implemented: true, Findings: []string{"D2", "D14"}, Milestone: "M-D1",
		Note: "A pilot rarely says where they are going and how high in one breath. What " +
			"they have already answered is kept while the rest is asked for, so the " +
			"second question does not throw away the answer to the first. What they say " +
			"now beats what they said a moment ago, which beats what they filed. A " +
			"request the pilot stopped answering goes stale rather than standing.",
	},
	{Spoken: true, ID: "DEL-DEST-001", Description: "destination resolved from the identifier the pilot gave", Implemented: true},
	{
		ID: "DEL-DEST-002", Description: "destination resolved from an unambiguous airport or city name",
		Implemented: false, Findings: []string{"D32"}, Milestone: "M-D4",
		Note: "Three fields are called Toronto, so Delivery asks for the identifier. But " +
			"ambiguity is a reason to ask, not a reason to reject every name: a name " +
			"matching exactly one field in the dataset should resolve.",
	},
	{
		ID: "DEL-DEST-003", Description: "a clearance limit that is a NAVAID, intersection or waypoint",
		Implemented: false, Findings: []string{"D31"}, Milestone: deferred,
		Note: "Deferred until routes and fixes are controller facts. The words and the " +
			"lost-comms meaning both depend on which kind of limit it is, so a free " +
			"string could not carry it honestly anyway.",
	},
	{
		ID: "DEL-ELIG-001", Description: "the flight is eligible for a departure clearance from this position",
		Implemented: true, Findings: []string{"D35"}, Milestone: "M-D5",
		Note: "Decided from the aircraft's own report and the field's published " +
			"reference point, which are facts already on the turn. An airborne " +
			"aircraft is sent to the radar controller that does issue an IFR pickup; " +
			"one on the ground more than five miles off is told what is seen and " +
			"asked. Only a placement the console is sure of refuses anybody: no " +
			"report, one older than two minutes, and a field with no coordinates all " +
			"clear the aircraft, because a real controller sees less than this and " +
			"takes the pilot's word for it. FlightView.Phase is not read — nothing " +
			"in this console writes it — and the judgement never reaches the gate: " +
			"where an aircraft is is not something anybody said.",
	},

	// Composing the clearance.
	{
		Spoken: true, ID: "DEL-IFR-001", Description: "IFR clearance: limit, route, altitude, departure frequency and beacon code",
		Implemented: true,
		Note: "Every element is resolved before it is spoken, and none is taken from the " +
			"model. Which elements are correct is a finer question than this entry: see " +
			"DEL-LIMIT-001, DEL-ROUTE-001, DEL-ALT-002 and DEL-FREQ-001.",
	},
	{
		ID: "DEL-IFR-002", Description: "a departure procedure assigned, with its transition",
		Implemented: true, Findings: []string{"D4", "D25", "D39", "D47", "D48", "D51", "D52", "D53", "D54", "D58", "D63", "D64", "D65"}, Milestone: "M-D6",
		Note: "Assigned from the runway in use and the filed route, and only where the " +
			"procedure has a radar vector segment — the kind 4-3-2 e.5 issues with " +
			"\"maintain (altitude)\", which is the sentence this controller says. A " +
			"climb-via procedure is left unassigned rather than cleared with a " +
			"sentence that would cancel the restrictions it publishes. Zero or " +
			"several matches assign none: array order is not an answer. Reading a " +
			"route out fix by fix is still not done and still needs a reason to.\n\n" +
			"D39, from the cockpit and then measured against the shipped CIFP: the " +
			"vector-segment filter rejects 32,909 of the 34,839 published SIDs " +
			"(94.5%), and at 2,165 of the 2,831 airports that publish any (76.5%) it " +
			"rejects all of them. Toronto's 28 are all vectored and so are Ottawa's, " +
			"Montreal's and Vancouver's, which is why the acceptance field never " +
			"showed it; Heathrow's 24 are all climb-via. The missing procedure then " +
			"costs the pilot the departure frequency and the initial climb as well. " +
			"D47, from the cockpit: a procedure with that vector segment publishes no " +
			"climb to inherit, so a profile that lets a SID supply the altitude has " +
			"nothing to take from one. Naming it anyway cleared the aircraft to no " +
			"altitude at all and told every position after this one that the climb was " +
			"already published. With 94.5% of SIDs vectored, that was every Canadian " +
			"SID clearance this console issued. Whether the flag is ever true of what " +
			"is left is D48, and is not answered here. " +
			"DEL-SID-001 is the sentence that unlocks them.",
	},
	{
		Spoken: true,
		ID:     "DEL-SID-001", Description: "\"climb via SID\" for a procedure with published crossing restrictions",
		Implemented: true, Findings: []string{"D39"}, Milestone: "M-D13",
		Note: "4-3-2 e.4, and which sentence a clearance carries is a fact about the " +
			"procedure rather than a choice: e.5's \"climb and maintain\" over a " +
			"climb-via departure cancels the restrictions on the chart (e.5 note 2). " +
			"Saying only the first sentence meant assigning only the first kind of " +
			"procedure, which was correct and cost 94.5% of the SIDs in the dataset " +
			"— every one at three airports in four. No altitude is assigned under " +
			"climb-via: the aircraft flies what the procedure publishes, the level " +
			"the pilot asked for becomes one to expect, and a readback that names no " +
			"altitude is complete because none was given.",
	},
	{
		ID: "DEL-DEPFREQ-002", Description: "the departure frequency wherever no assigned SID excuses it",
		Implemented: true, Findings: []string{"D39"}, Milestone: "M-D13",
		Note: "3-9-3 a.1 requires it and permits omission only where an assigned SID " +
			"publishes it. Omission had become automatic the moment a procedure was " +
			"assigned, whether or not this console could have named the position; now " +
			"a field it can name one for gets it either way, because including it is " +
			"never wrong and omitting it is only sometimes right. The exemption is " +
			"what covers a field working several departure sectors, which is the case " +
			"it exists for.",
	},
	{
		ID: "DEL-LIMIT-001", Description: "the clearance limit is spoken with the word \"airport\"",
		Implemented: true, Findings: []string{"D7"}, Milestone: "M-D5",
		Note: "7110.65 4-2-1 b.1 and 4-3-2 b.1(a). Said after the field's name and after " +
			"a spelled identifier alike, because a limit is an airport either way and " +
			"the word is what separates it from a NAVAID or a waypoint of the same " +
			"name. A pilot flies towards whichever they heard.",
	},
	{
		ID: "DEL-ROUTE-001", Description: "\"as filed\" said only when a filed route was read and still stands",
		Implemented: true, Findings: []string{"D9", "D23"}, Milestone: "M-D5",
		Note: "Said only when a route was actually read: 4-3-3 allows the abbreviated " +
			"form when the filed route is unchanged and the facilities concerned have " +
			"it, and with nothing filed neither holds. A plan filed from another field " +
			"is not this departure's and is left alone; a plan naming no origin is not " +
			"evidence of anything and is used, because refusing those would refuse " +
			"most of what a simulator files. A clearance with no route element is not " +
			"a complete clearance (4-3-2 d) and records that it has none — this " +
			"controller cannot invent a route. That the route has not changed since is " +
			"covered from the other side: a changed plan retires the session " +
			"(DEL-ID-003), which is blunter than re-checking at readback.",
	},
	{
		ID: "DEL-ROUTE-002", Description: "the cleared route and each element's provenance are retained",
		Implemented: true, Findings: []string{"D23"}, Milestone: "M-D5",
		Note: "The route is stored on the clearance rather than deferred to, so \"what " +
			"route was cleared?\" has an answer after the plan has been refetched, " +
			"amended or removed. The limit and the level each say whether they were " +
			"spoken or read off the strip; one boolean used to answer for both, and a " +
			"correction or an amendment has to know which it is changing.",
	},
	{
		Spoken: true, ID: "DEL-ALT-001", Description: "the requested cruise altitude, said as an altitude or a flight level",
		Implemented: true,
		Note: "The value is the pilot's own request, bounded and checked, and altitude " +
			"against flight level is decided by the field's published transition " +
			"altitude rather than by a number written in here.",
	},
	{
		ID: "DEL-ALT-002", Description: "an initial climb altitude with an \"expect\" element",
		Implemented: true, Findings: []string{"D4", "D36", "D39", "D40", "D55"}, Milestone: "M-D13",
		Note: "Every Toronto departure carries a radar vector segment, so 4-3-2 e.5 " +
			"applies and \"climb and maintain (requested)\" is correct there — the " +
			"element is right at the acceptance facility without an initial climb at " +
			"all. What is still missing is a field where it is not: \"climb via SID\" " +
			"for a procedure with published crossing restrictions, and the \"expect\" " +
			"element for a level that is not the one the pilot asked for. The " +
			"procedure's own first altitude is not it: at Toronto that is a thousand " +
			"feet, which is where the first leg ends.\n\n" +
			"D39, from the cockpit: a pilot cleared off the ground straight to their " +
			"cruise level noticed. Under climb-via the answer is the procedure's own " +
			"altitudes and the \"expect\" element, both of which this now says. Where " +
			"the procedure carries a vector segment there is still no initial climb " +
			"and none is needed: 4-3-2 e.5 issues the level, which is what happens at " +
			"the acceptance field. The ten minutes in the expect element is a " +
			"convention rather than a published fact and is named as one in the " +
			"phraseology; nothing in the dataset says what a facility uses, and the " +
			"element matters under lost communications rather than only as manners.\n\n" +
			"D40, from the cockpit again, at a field where the vector-segment argument above " +
			"does not hold: 4-3-2 e.5 issues a level, and the level this was issuing was the " +
			"filed cruise. Ottawa Terminal stops at 12,500 feet and the flight was cleared to " +
			"FL340 off the gate, which is twenty-one thousand feet of a centre's airspace. The " +
			"published boundary now decides it — the highest whole thousand this facility owns " +
			"over its own field — and e.3's expect element carries the rest. The terminal area " +
			"counts whichever airport the boundary file filed it under, because one TRACON " +
			"serves several fields and Ottawa's volume is published under CYND.\n\n" +
			"D55: twelve thousand on every clearance is the airspace answering alone. " +
			"A SID's own published limit — an at, an at-or-below or the top of a between " +
			"restriction off the runway onto the filed transition, not climbed past by a " +
			"later floor — now bounds it too, and the lower wins. The chart's \"maintain\" " +
			"line is not in ARINC 424, so a vector SID like CYOW4 still has nothing to read.",
	},
	{
		ID: "DEL-ALT-003", Description: "altitude phrasing at a field that publishes no transition altitude",
		Implemented: true,
		Note: "Said in feet. Eighteen thousand is the answer in one part of the world " +
			"and not in others, so a level nobody published is not assumed.",
	},
	{
		ID: "DEL-ALT-004", Description: "the requested level checked for availability rather than only for syntax",
		Implemented: false, Findings: []string{"D36"}, Milestone: "M-D6",
		Note: "Any whole hundred between 1,000 and 60,000 feet is issued. Nothing knows " +
			"whether it is above the route minimum, within the aircraft's capability, " +
			"or available from the unit that would have to work it.",
	},
	{
		ID: "DEL-FREQ-001", Description: "the departure frequency at a field publishing more than one position",
		Implemented: true, Findings: []string{"D3", "D50"}, Milestone: "M-D6",
		Note: "Not by picking a sector, which the data cannot do: CYYZ publishes both " +
			"positions as \"Departures\" and nothing associates either with a runway. " +
			"3-9-3 a.1 omits the frequency once a SID is assigned and it is published " +
			"on the chart, which is how a real Toronto clearance manages. A field " +
			"with exactly one position still names it; one with several and no " +
			"procedure to assign says nothing and records that it could not.\n\n" +
			"D50: several positions and several frequencies are different facts, and " +
			"this counted the wrong one. A field publishing one role more than once on " +
			"the same number — a tower listed per runway end, a ground position per " +
			"terminal — read as ambiguous and named nothing, so a pilot was protected " +
			"from an ambiguity that did not exist. Distinct channels are counted now, " +
			"which is what Ground does and for the same CYOW evidence. Genuinely " +
			"different numbers are named too, and which one is read from the names the " +
			"field published them under: contract.Sectors answers which of Toronto's " +
			"Ground South, Ground North and Ground Center works an aeroplane where this " +
			"one is, and the first published is what a role falls back to when nothing " +
			"published distinguishes them. Naming one is safe here in a way it would not " +
			"be at a real facility: routing assigns a transcript by the frequency the " +
			"pilot keyed up on, so every published frequency for a role reaches that " +
			"role, and the only pilot who cannot act on the answer is the one given none.",
	},
	{
		ID: "DEL-SQUAWK-004", Description: "jurisdiction code blocks, and a code that survives the whole flight",
		Implemented: false, Findings: []string{"D26"}, Milestone: deferred,
		Note: "Two things the pool does not do. Real allocation hands each facility a " +
			"block and nothing published says which; the console-wide pool is a " +
			"stronger guarantee than per-facility blocks would be, so this is a " +
			"fidelity gap rather than a safety one. And nothing refreshes a lease " +
			"after Delivery hands the aircraft on, so a flight longer than the lease " +
			"could in principle have its code reused underneath it. The lease is " +
			"twelve hours and the explicit releases cover the ordinary case; making " +
			"it exact means a component that watches flights rather than clearances.",
	},
	{
		ID: "DEL-SQUAWK-001", Description: "a beacon code that is stable for one flight across restarts and reissues",
		Implemented: true,
		Note:        "Derived from the flight identity and stepped over the reserved codes.",
	},
	{
		ID: "DEL-SQUAWK-002", Description: "a facility-wide code allocation with no duplicates in it",
		Implemented: true, Findings: []string{"D26", "D41"}, Milestone: "M-D11",
		Note: "contract.BeaconCodes is the pool and internal/redis implements it, the " +
			"way the runway authority is implemented: two leased keys per " +
			"assignment, one answering whether a code is free and one answering what " +
			"an aircraft already holds. The second is what makes asking twice safe — " +
			"a reissued clearance, a corrected readback and a recovered turn all ask " +
			"again and all three get the code the pilot wrote down.\n\n" +
			"The pool is shared across the console rather than per airport. A code " +
			"has to be unique among the aircraft one radar can see, which is wider " +
			"than one field: two aircraft at adjacent airports appear on the same " +
			"departure controller's screen. Per-facility blocks are how the real " +
			"allocation works and nothing published says which block belongs to " +
			"which facility, so the wider guarantee is the one that can be kept.\n\n" +
			"Codes come back where a clearance stops standing: cancelled, never " +
			"received, withdrawn by an emergency, or belonging to a flight session " +
			"that ended. An amendment is not one of those and the aircraft keeps its " +
			"code, because an amendment changes the level rather than the aircraft's " +
			"identity to radar. The lease is the backstop for the console that died " +
			"holding one.\n\n" +
			"A pool that cannot be reached falls back to the derivation, which is " +
			"what this controller did on every clearance until now, and records that " +
			"the code went out unreserved. A pool with nothing left to assign stands " +
			"the pilot by: a clearance is issued to a code, and there is no element " +
			"to leave out.",
	},
	{
		ID: "DEL-SQUAWK-003", Description: "the assigned code checked against the transponder the aircraft is showing",
		Implemented: true, Findings: []string{"D61"},
		Note: "Asks once, on the transponder the simulator reports rather than on what " +
			"the pilot says they set.",
	},

	// VFR and mixed rules.
	{
		Spoken: true, ID: "DEL-VFR-001", Description: "a VFR departure: a code, a channel and the pressure",
		Implemented: true,
		Note: "It approves nothing. Leaving the ground is a runway and the runway is " +
			"Tower's, so nothing in the sentence says a pilot may go.",
	},
	{
		Spoken: true, ID: "DEL-VFR-002", Description: "local and departing VFR are different flights",
		Implemented: true, Findings: []string{"D29"}, Milestone: "M-D10",
		Note: "Every VFR request produced the same three sentences and the clearance " +
			"recorded nothing about the flight, so a later one was always a repeat: a " +
			"pilot who had been flying circuits and now wanted to leave to the north " +
			"was told they already had what they were asking for. The kind is " +
			"recorded and it is what decides whether the request is a repeat, along " +
			"with where a departing flight said it was going. It changes one thing in " +
			"the words — an aircraft staying in the circuit is not sent to Departure " +
			"— and everything for the positions that read the strip. A pilot who did " +
			"not say which gets the ordinary answer rather than a question.\n\n" +
			"The slot it needs was measured three ways. As a bullet of its own it " +
			"cost an existing corpus case, twice, in two different wordings; folded " +
			"onto the vfr_request intent line the same words cost nothing. The prompt " +
			"budget is not only length, and where a thing is said changes what it " +
			"costs — see D29 for the numbers.",
	},
	{
		Spoken: true, ID: "DEL-VFR-003", Description: "special VFR is refused and sent to the control zone's owner",
		Implemented: true, Findings: []string{"D29"}, Milestone: "M-D10",
		Note: "Authority to operate in a control zone below the visual minima, and the " +
			"control zone is Tower's. This position has no view of the zone and " +
			"nothing to weigh the request against; what it does have is a squawk " +
			"code, and answering with one would look to the pilot exactly like being " +
			"given what they asked for. A field with no published Tower gets the " +
			"refusal without a channel.",
	},
	{
		ID: "DEL-VFR-004", Description: "controlled VFR, composite plans and VFR release during a delay",
		Implemented: false, Findings: []string{"D29"}, Milestone: deferred,
		Note: "The rest of D29's list, each waiting on something that does not exist " +
			"yet. CVFR needs the airspace class at the aircraft, which nothing " +
			"publishes. A composite VFR/IFR plan needs a filed plan that can express " +
			"one. A VFR release during a delay is part of the release lifecycle and " +
			"belongs to M-D12 rather than here.",
	},
	// Acceptance.
	{Spoken: true, ID: "DEL-READBACK-001", Description: "clearance readback validated on the code and the assigned altitude", Implemented: true},
	{
		ID: "DEL-READBACK-002", Description: "bounded reminders when a readback never comes",
		Implemented: true, Findings: []string{"D62"},
		Note: "The activation component fires the timer in production, so a clearance " +
			"nobody read back is asked about again rather than left standing. What " +
			"happens after the last reminder is DEL-READBACK-003's problem.",
	},
	{
		Spoken: true,
		ID:     "DEL-READBACK-003", Description: "required elements derived from what was issued, under the facility's profile",
		Implemented: true, Findings: []string{"D20", "D42", "D44"}, Milestone: "M-D8",
		Note: "The contract is built from the clearance that went out. The code always " +
			"has to come back; the level has to under the FAA order, and under the " +
			"Canadian one only when the clearance amended it (TC AIM RAC 6.1). The " +
			"limit is checked when the pilot says it and never required: both orders " +
			"ask that what came back is correct (2-4-3), not that everything came " +
			"back, and a pilot who does not name the airport has said nothing wrong. " +
			"The departure procedure is measured and refused in D42 — the slot it " +
			"needs cost an existing corpus case and would almost never fire. The " +
			"route, the departure frequency and the callsign are still unchecked — the first two because a pilot reading back \"as " +
			"filed\" is repeating a deferral rather than a route, and the callsign " +
			"because the identity fence already refuses a readback in somebody else's " +
			"name before this is reached. After the asking budget runs out the " +
			"clearance is recorded unacknowledged rather than left looking accepted. " +
			"The limit being checked only when the pilot says it is what made D44 " +
			"visible: a departure procedure is named after the field being left, so " +
			"\"CYOW4 departure\" was read as a destination and corrected against the " +
			"one the pilot had named right. Saying it wrongly outranks not saying it, " +
			"so that answered ahead of the code this readback was actually missing.",
	},
	{
		ID: "DEL-READBACK-004", Description: "a transcription artifact is not treated as a wrong readback",
		Implemented: true, Findings: []string{"D8", "D43"}, Milestone: "M-D8",
		Note: "Two things that looked identical and are not. An element said wrongly is " +
			"corrected by saying that element right — \"negative, squawk one five four " +
			"one\" — rather than by reading the whole clearance again, which is longer, " +
			"likelier to be misheard a second time, and tells a pilot who transposed " +
			"two digits that everything they wrote down is in doubt. An element not " +
			"said at all is asked for, and nothing is reissued or withdrawn: a " +
			"readback the model extracted no slots from was being refused as a wrong " +
			"one. A level that lost a digit in transcription is still corrected, " +
			"because this console cannot tell that from a pilot who said two thousand " +
			"nine hundred, and 2-4-3 wants the item to be correct either way. The " +
			"artifact that cost a live flight its handoff was not a damaged word but " +
			"an undamaged number: the transcriber writes \"squawk 2270\" where every " +
			"example in the prompt said \"squawk two two seven zero\", and the code " +
			"came back unextracted from a readback that was otherwise perfect (D43). " +
			"The prompt now says the words it is given are machine transcription.",
	},
	{
		ID: "DEL-READBACK-005", Description: "a readback timer fenced to the clearance that set it",
		Implemented: true, Findings: []string{"D20"}, Milestone: "M-D8",
		Note: "Every readback deadline names the clearance it is about, and one that " +
			"names a clearance no longer in force reminds nobody and spends no " +
			"reminder. Setting a new deadline does not un-fire the old one, so a " +
			"correction or an amendment leaves both in flight; acting on the stale one " +
			"chases a pilot about a clearance they heard seconds ago.",
	},

	// What became of what was said.
	{ID: "DEL-DELIVERY-001", Description: "a clearance the aircraft never received is withdrawn", Implemented: true},
	{
		ID: "DEL-DELIVERY-002", Description: "every stateful transmission is compensated when it fails",
		Implemented: true, Findings: []string{"D28"}, Milestone: "M-D8",
		Note: "Five transmissions change something and one of them used to be undone. " +
			"Each now records what it meant when it goes out, because a delivery " +
			"result carries an ID and nothing else, and two transmissions with the " +
			"same words can mean different things — a clearance and the correction of " +
			"one are the same sentence.\n\n" +
			"A first clearance that never arrives is withdrawn: they were never " +
			"cleared. A correction or an amendment that never arrives restores what " +
			"the aircraft already held, where withdrawing left a pilot who misread " +
			"one digit with no clearance at all. A handoff leaves the aircraft on " +
			"this frequency, because a pilot who never heard the channel is still on " +
			"it. A squawk query and a readback reminder give their budgets back, " +
			"because a question nobody was asked is not one that was asked.\n\n" +
			"The undo runs in the reducer rather than the handler, so a result that " +
			"arrives twice compensates once and one that arrives after the pilot has " +
			"read the clearance back compensates not at all — the readback is proof " +
			"they received it, and it outranks a radio report that says otherwise. A " +
			"session that ends forgets what it was waiting on, so a late result " +
			"cannot edit the next flight's state.",
	},

	// Handing the aircraft on.
	{
		ID: "DEL-HANDOFF-001", Description: "handoff to Ground on the channel the field publishes",
		Implemented: true,
		Note: "A field publishing several Ground positions gets the role and no number: " +
			"2-1-17 allows \"contact Ground\", and naming the wrong one of Toronto's " +
			"three is worse than naming none.",
	},
	{
		ID: "DEL-STRIP-001", Description: "the accepted clearance reaches the roles that work the aircraft next",
		Implemented: true, Findings: []string{"D24"}, Milestone: "M-D5",
		Note: "contract.Strip is the public departure record and contract.Strips the " +
			"port: one strip per flight, written here and read by anybody. It goes up " +
			"when the aircraft has the clearance — the radio confirmed it, or the " +
			"pilot read it back — and never at the moment it was spoken, because a " +
			"clearance nobody received was never issued. It carries what the aircraft " +
			"is cleared to do and nothing about how the conversation went. An " +
			"amendment replaces it, a cancellation, an emergency, a failed delivery " +
			"and a flight session that ended all take it down, and it is fenced on " +
			"the moment the clearance was issued so an overtaken console cannot " +
			"reinstate one. A store that refuses or fails is recorded rather than " +
			"fatal: a pilot who has been cleared must not have their turn " +
			"dead-lettered because a side record could not be written.",
	},

	// The field's own conditions.
	{
		ID: "DEL-WX-001", Description: "the altimeter setting from the field's own observation",
		Implemented: false, Findings: []string{"D5"}, Milestone: "M-D7",
		Note: "Read in the convention the station published, and correctly omitted when " +
			"the report carried no pressure. But an observation over ninety minutes " +
			"old is dropped in silence, and 2-7-2 requires a setting to all departures " +
			"— with words of its own for one more than an hour old.",
	},
	{
		ID: "DEL-ATIS-001", Description: "an ATIS edition: advising it, and hearing the pilot report one",
		Implemented: true, Findings: []string{"D6", "D17", "D41"}, Milestone: "M-D7",
		Note: "\"With information Bravo\" is heard now, and a pilot who has not got the " +
			"current letter is asked to have it.\n\n" +
			"Nothing publishes a letter this console could read, so the field's own observation " +
			"carries one maintained here, advancing only on a material change so it does not " +
			"roll with every METAR.\n\n" +
			"The runway on the broadcast is contract.Configuration's, because it has to be the " +
			"one Ground taxies to and Tower clears onto.\n\n" +
			"D17's four states are four answers and this controller keeps them apart: the field " +
			"publishes none, which is the only case it may say so in; the letter is current; the " +
			"letter is stale or was never reported; and this console could not find out, which " +
			"is its own problem and never a statement about the facility. 2-9-2 c.2 covers the " +
			"pilot who cannot get it, and Delivery's share of 3-9-1 is the altimeter it already " +
			"gives. Ground and Tower keep their own share.",
	},

	// Changing or ending a clearance.
	{
		ID: "DEL-AMEND-001", Description: "a clearance amended after it was issued",
		Implemented: true, Findings: []string{"D12", "D56"}, Milestone: "M-D9",
		Note: "A request for a different destination or level while holding a clearance " +
			"replaces it, and is said as an amendment (4-2-5) rather than as a fresh " +
			"clearance: a pilot who has written the first one down needs to know " +
			"before the words start. The code is kept, because it is the aircraft's " +
			"rather than the clearance's. Asking again for what they already hold is " +
			"still the same clearance said again, not an amendment. v1 never finished " +
			"this — its own gap list named pre-departure amendment as its one " +
			"unimplemented item.",
	},
	{
		Spoken: true, ID: "DEL-CANCEL-001", Description: "a pilot cancelling IFR",
		Implemented: true, Findings: []string{"D10"}, Milestone: "M-D9",
		Note: "Answered with 4-2-10 b and nothing else, because 2-1-4's note makes " +
			"cancelling solely the pilot's prerogative — there is nothing to approve " +
			"or argue with. Everything the console believed because of the clearance " +
			"goes with it: the readback timer, the transponder check and the handoff " +
			"to Ground. Cancelling nothing is said plainly rather than as say again.",
	},
	{
		Spoken: true, ID: "DEL-UNABLE-001", Description: "the pilot refusing an element of what was issued",
		Implemented: true, Findings: []string{"D12"}, Milestone: "M-D9",
		Note: "The clearance stands. This controller does not withdraw one because " +
			"somebody said they cannot take part of it, and it does not invent a " +
			"different one either — the only altitude it issues is one the pilot " +
			"asked for, so it asks. A refusal that does not say which part is asked " +
			"which part, rather than guessed at.",
	},
	{
		ID: "DEL-SID-002", Description: "\"(SID) departure, (transition) transition, then as filed\" under the FAA order",
		Implemented: true, Findings: []string{"D66"}, Milestone: "M-D14",
		Note: "7110.65 4-3-3: a SID is stated on its own and \"then, as filed\" defers " +
			"only the route after it, because SIDs are excluded from \"cleared as " +
			"filed\" (Note 1). Out of San Francisco the filed SFO5 was replaced by " +
			"SAHEY4 and the clearance said \"SAHEY four departure as filed\". Other " +
			"standards keep \"as filed\" until their own wording is checked.",
	},
	{
		Spoken: true, ID: "DEL-SID-003", Description: "a pilot asking for a departure procedure by name",
		Implemented: true, Findings: []string{"D66"}, Milestone: "M-D15",
		Note: "4-3-2 c's note expects a pilot who does not want the SID issued, \"or " +
			"any other SID published for that location\", to say so, and 2-1-18 answers " +
			"a request approved or \"unable\" with a reason. The name the model heard is " +
			"resolved against the field's published SIDs — the number exactly, the " +
			"letters within one edit and only if one procedure is that close — and only " +
			"the published identifier is ever said. Granted only off the runway in use " +
			"and onto the filed route; granting reissues the clearance as an amendment, " +
			"and the choice holds for later reissues while it can still be flown. A " +
			"refusal leaves the clearance as it was. Which runway the aircraft is given " +
			"is Ground's and Tower's, and neither checks it against the SID yet.",
	},
	{
		Spoken: true, ID: "DEL-SID-004", Description: "a pilot asking to depart with no SID",
		Implemented: true, Findings: []string{"D66"}, Milestone: "M-D16",
		Note: "4-3-2 c assigns the filed route when \"the pilot has indicated that he/she " +
			"does not wish to use a SID\", which is theirs to decide, so it is never " +
			"refused: the clearance is issued or amended with no procedure and an " +
			"altitude to maintain (4-3-3). An \"unable\" naming the SID asks which " +
			"departure they want, or no SID.",
	},
	{
		ID: "DEL-SID-005", Description: "a departure procedure amended when the field turns round",
		Implemented: true, Findings: []string{"D67"}, Milestone: "M-D17",
		Note: "A SID serves the runway it was assigned for, and a new METAR can turn the " +
			"field round after the clearance is issued. While the pilot is still on the " +
			"frequency, a clearance whose procedure does not serve the runway in use is " +
			"amended (4-2-5) onto the departure for the new runway, or onto none, built " +
			"from what the aircraft already holds and keeping the code. An aircraft " +
			"already with Ground is not told: no seat relays Delivery's clearance.",
	},
	{
		ID: "DEL-DELAY-001", Description: "not ready to copy, clearance on request, and a delay the pilot is told about",
		Implemented: false, Findings: []string{"D27"}, Milestone: "M-D12",
		Note: "State is either no clearance or a whole one. Real Delivery spends much of " +
			"its time between the two.",
	},
	{
		ID: "DEL-RELEASE-001", Description: "a clearance void time at a field that releases nobody",
		Implemented: true, Findings: []string{"D16"}, Milestone: "M-D12",
		Note: "A towered field puts its own aircraft on the runway and its clearance " +
			"stands until somebody says otherwise. A field with no published Tower " +
			"has nobody to do that, so the clearance carries its own limit — and " +
			"which of the two a field is is the published position list, not a guess.\n\n" +
			"The expiry is the part worth getting right. A void time that passes " +
			"cancels neither the flight plan nor the route: what it withdraws is " +
			"authority to depart, until a new release. So the clearance is marked and " +
			"not deleted, the pilot is asked their intentions by the time the " +
			"clearance itself named, and asking again is a request for a release " +
			"rather than a repeat of words with a passed time in them. An aircraft " +
			"seen airborne before the time is left alone; one nobody can currently " +
			"see is not assumed to have gone.\n\n" +
			"The ten minutes is a controller judgement stated as one. Real void times " +
			"are tied to a release window from the controlling agency and this " +
			"console has no release to tie one to.",
	},
	{
		ID: "DEL-RELEASE-002", Description: "hold for release, release times, ground stops and departure slots",
		Implemented: false, Findings: []string{"D27"}, Milestone: deferred,
		Note: "Every one of these is an answer to \"may this aircraft go\" that comes " +
			"from outside the console, and there is no fact carrying it. A hold for " +
			"release, a release time, a call for release, a ground stop and an EDCT " +
			"are all the controlling agency's, and inventing any of them would be " +
			"inventing authority — the one thing a clearance must never contain. " +
			"D27 says as much about EDCT and ground stops specifically. Until such a " +
			"fact exists these stay out of the profile rather than being simulated, " +
			"and a pilot at a field subject to one is worked as though they were not.",
	},
	{
		ID: "DEL-RELEASE-003", Description: "clearance on request, readiness to copy, and delay updates",
		Implemented: false, Findings: []string{"D27"}, Milestone: deferred,
		Note: "Two different reasons for one entry. \"Clearance on request\" is a state " +
			"this console cannot truthfully be in: it composes clearances itself and " +
			"waits on nobody, so saying it would be describing a delay that is not " +
			"happening. Readiness — \"stand by\", \"not ready to copy\", \"ready now\" " +
			"— is real and is a prompt intent away, and the prompt has cost an " +
			"existing corpus case twice (D42, D29). It is worth measuring in the " +
			"folded form D29 found, and worth doing after something is actually " +
			"waiting on the pilot's readiness.",
	},
	{
		ID: "DEL-RELEASE-004", Description: "pre-taxi clearance validation at a staffed FSS site",
		Implemented: false, Findings: []string{"D27"}, Milestone: deferred,
		Note: "Canadian procedure at fields with a flight service station, and nothing " +
			"published says which fields have one or that an FSS is staffed. The " +
			"position list distinguishes a field with a Tower from one without, which " +
			"is what DEL-RELEASE-001 needs; it does not distinguish an FSS site from " +
			"an aerodrome with nobody at all.",
	},

	// When something is wrong with the aircraft.
	{
		Spoken: true, ID: "DEL-EMERG-001", Description: "a distress or urgency declaration on the Delivery frequency",
		Implemented: true, Findings: []string{"D13"}, Milestone: "M-D3",
		Note: "Distress and urgency are kept apart because the book does (10-1-1 b) and " +
			"because only distress has the right of way over everything (2-1-4 a). " +
			"Neither needs the word: smoke in the cockpit is distress whether or not " +
			"anybody said mayday (10-1-1 c). The answer acknowledges and asks " +
			"intentions, which is the one item of 10-2-1 a this controller does not " +
			"already have, and a clearance nobody has accepted is withdrawn rather " +
			"than chased. What it does not do is coordinate or alert anybody: that is " +
			"10-1-3's maximum assistance and needs a facility this console does not " +
			"model.",
	},

	// What this controller is, and how it is proved.
	{
		ID: "DEL-PROFILE-001", Description: "a stated jurisdiction and facility procedure profile",
		Implemented: true, Findings: []string{"D18"}, Milestone: "M-D2",
		Note: "Chosen from the country the dataset publishes for the field, never from " +
			"its identifier, and recorded on the flight with whether that country was " +
			"one this controller knows. Two profiles exist because two orders " +
			"disagree about acknowledgement: FAA 2-4-3 wants every item back, TC AIM " +
			"RAC 6.1 takes the code. Both assume a controlled aerodrome, which is an " +
			"assumption and not yet a selection — see DEL-RELEASE-001.",
	},
	{
		ID: "DEL-LANG-008", Description: "a judgement the model produced but this console could not read",
		Implemented: true, Findings: []string{"D38"}, Milestone: "M-D4",
		Note: "The configured model degenerates into a run of pad tokens once the " +
			"prompt passes a certain length, and the first input it stopped " +
			"answering was a mayday — D13 arriving through a door nobody was " +
			"watching. An unreadable answer is asked once more under an id of its " +
			"own, since the shared cache would hand back the same text; a second one " +
			"is the safe outcome. The prompt is kept short on purpose and the " +
			"acceptance suite is what says when it is too long.",
	},
	{
		ID: "DEL-TEST-001", Description: "every pilot-initiated use case proved against the real language model",
		Implemented: true, Findings: []string{"D19"}, Milestone: "M-D2",
		Note: "The corpus is what pilots say, including the live transcript that started " +
			"the hardening pass and the readback as this console's own transcriber " +
			"damaged it. `make test-model` runs it through the production prompt, " +
			"parser and confidence gate against the configured Ollama; a test in the " +
			"ordinary build fails when a use case marked Spoken has no words to prove " +
			"it with. What is asserted is the committed intent and what was said back, " +
			"never a confidence decimal. Varying the provider seed would be stronger " +
			"and needs a knob in internal/llm.",
	},
	{
		ID: "DEL-MEDIA-001", Description: "clearance delivery by relay, pre-taxi validation, PDC or CPDLC",
		Implemented: false, Findings: []string{"D33"}, Milestone: deferred,
		Note: "Deferred while the product is direct voice. They are not one transport " +
			"around one acknowledgement rule: a relay needs prefixed wording, PDC needs " +
			"no readback, CPDLC needs a crew response. The typed panel is a way of " +
			"speaking, not a data-link clearance.",
	},

	{ID: "DEL-FIELD-001", Description: "no airport record becomes stand by, never a clearance to nowhere", Implemented: true},
}

func UseCases() []UseCase { return append([]UseCase(nil), useCases...) }
