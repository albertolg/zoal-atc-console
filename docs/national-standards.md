# Whose rules a position works to

A controller works to the air traffic order of the state it is in. In the
United States that is FAA JO 7110.65; in Canada NAV CANADA's MATS and the TC
AIM; in the United Kingdom CAP 413 on top of ICAO; in the EU SERA, which is
ICAO PANS-ATM (Doc 4444) and Annex 10 made law; almost everywhere else Doc 4444
with national differences filed against it. FAA wording is not a default:
a pilot at Frankfurt who hears "climb and maintain one two thousand, contact
Langen Radar one two zero point eight" hears an American controller, and a
pilot who reads back "climb to flight level one two zero" there is right.

This document is the audit of all seven controllers against that rule, taken on
15 November 2026 from `main` at 6539569a. It lists what each role says or does
that belongs to one state's order and is said everywhere, where the evidence for
the other states' form is, and the milestones that close each gap.

## What decided it before this pass

Only Delivery chose a standard. `delivery/profile.go` reads the field's
published country (`contract.Airport.Country`, the ISO 3166-1 alpha-3 code
apt.dat leads with) and works `CAN` to the Canadian order, `USA` to the FAA's,
any other named country to ICAO, and a field naming none to Canada, recording
the choice as `delivery.profile_selected`. What the profiles change is readback
completeness and climb-via, not wording.

Two other roles asked the question privately, each with its own parser of the
same string: Center (`countryCode`, for "landing south" and descend-via) and
Approach (`unitedStates`, for "expect visual approach"). Ground's
`AcceptanceProfile` names the FAA order but is a test fixture; nothing selects
it at run time. Tower, Departure and Oceanic do not ask.

Three copies of one parse is the argument for one answer. `contract.StandardOf`
(N1) is a facility fact in the shape `Configuration` and `Telephony` already
have. It holds no role vocabulary and authorizes nothing, and it returns a value
the role acts on. What each role *says* under a standard stays in that role.

## The standards

| Standard | Countries (alpha-3) | Source |
|---|---|---|
| `faa` | USA and its territories (PRI, GUM, VIR, ASM, MNP) | FAA JO 7110.65, AIM |
| `canada` | CAN | NAV CANADA ATC MANOPS, TC AIM RAC/COM |
| `uk` | GBR, and the Crown Dependencies GGY, JEY, IMN | CAA CAP 413 |
| `icao` | every other country the dataset names | ICAO Doc 4444 (PANS-ATM), Annex 10 Vol II, Doc 9432; SERA in the EU |
| unknown | a field that names no country, or one typed by hand | — |

Unknown is not ICAO. A field whose country is blank or misspelled keeps the
wording each role has today, and nothing changes for it, because the fixtures
and most of the verified flying are Canadian and American fields.

## Findings

Severity: **A** a pilot hears a different country's standard on every flight;
**B** a procedure or unit that is wrong for the state; **C** a minor form.

### Every role

| ID | Finding | FAA / Canada | ICAO / UK | Sev |
|---|---|---|---|---|
| NAT-F1 | `FrequencyHz.Spoken` always says "point". | "one two four point six five" (7110.65 2-4-17, AIM 4-2-9) | "one two four decimal six five" (Annex 10 Vol II 5.2.1.4.1.4; SERA.14035(a)(6)); CAP 413 the same. The AIM itself notes ICAO's "decimal". | A |
| NAT-F2 | The shared readback check reads "point" as a decimal and not "decimal", so an ICAO frequency is two numbers to the model. | — | — | A, with F1 |
| NAT-F3 | Every judge prompt's examples are North American ("point", "altimeter"). A European pilot says "decimal" and "QNH". Recorded for each role's `make test-model` corpus. | | | C |

### Delivery

| ID | Finding | Sev |
|---|---|---|
| NAT-D1 | Under the ICAO profile a non-SID climb is still "climb and maintain (altitude)". Doc 4444 12.3.1.2 is "CLIMB TO (level)", an altitude said with "FEET" (Doc 4444 level expressions). CAP 413 omits "to" before a flight level ("climb flight level eight zero") and keeps it for an altitude ("climb to altitude three thousand feet"). | A |
| NAT-D2 | GBR and the EU states get the ICAO profile, which is right for SERA. The UK's own forms (D1) need a UK profile. | B |
| NAT-D3 | Start-up approval. European fields issue "start-up approved" with or after the clearance; nothing here models it. | B, open |

### Ground

| ID | Finding | Sev |
|---|---|---|
| NAT-G1 | "pushback is not a Ground service, push at your own discretion" is US ramp practice. Under ICAO, Ground or Apron approves push ("push back approved, facing east"). In Canada it depends on the field (an apron at CYYZ). | B, open |
| NAT-G2 | Taxi is "taxi to runway two seven via Alfa, Bravo". FAA 3-7-2 leads with the runway ("runway two seven, taxi via…"); Doc 4444 12.3.4.7 is "taxi to holding point (name) runway (number) via…". The current form is the Canadian one, which this role was hardened at. | C |
| NAT-G3 | Frequency words (F1). | A |

### Tower

| ID | Finding | Sev |
|---|---|---|
| NAT-T1 | Wind is "wind two seven zero at one zero". ICAO and CAP 413 say "wind two seven zero degrees one zero knots", with gusts as "gusting two five knots" and variable as "wind variable five knots". | A |
| NAT-T2 | "Cleared for the option" is an FAA clearance (7110.65 3-8-1). ICAO has none; outside the US the answer is touch and go, stop and go or full stop. | B |
| NAT-T3 | "Fly runway heading" (7110.65 4-3-2). ICAO and CAP 413 say "climb straight ahead" or give the heading. | B, open (verify) |
| NAT-T4 | Frequency words (F1). | A |

### Departure

| ID | Finding | Sev |
|---|---|---|
| NAT-P1 | Identification is "radar contact" (7110.65 5-3-3). Doc 4444 surveillance phraseology and CAP 413 say "identified"; not identified is "not identified". NAV CANADA's "radar identified" is unverified here and Canada is left as it is. | A |
| NAT-P2 | "Climb and maintain" and "descend and maintain" (D1's rule). | A |
| NAT-P3 | The safety alert is "traffic alert … advise you climb immediately" (7110.65 2-1-6). Doc 4444's avoiding action is a horizontal manoeuvre, "turn left immediately heading…, traffic…". A vertical resolution has no ICAO phraseology. | B, open |
| NAT-P4 | Frequency words (F1). | A |
| NAT-P5 | "Radar contact" always carried the position. FAA JO 7110.65 5-3-6 does not ask for it for a departure identified within a mile of the takeoff runway end, and CAP 493 (Section 1 Chapter 6, 9.2 and Table 3) does not for the departing aircraft method. Left out there; Canada's MANOPS is not public and Doc 4444 was not read, so elsewhere it stays (`docs/departure.md` P67). | C, done |

### Approach

| ID | Finding | Sev |
|---|---|---|
| NAT-A1 | Identification (P1). | A |
| NAT-A1b | "Radar contact" always carried the position. FAA JO 7110.65 5-3-7 has it "if required", and 5-3-6 requires it for an identification by transponder or by turns. Left out in FAA states for an aircraft a radar position handed over on its discrete code (5-4-3, 5-4-6), and for one whose own position report matched (5-3-2). No other state's rule was read for arrivals, so elsewhere it stays (`docs/approach.md` A175). | C, done |
| NAT-A2 | Climb and descend wording (D1). | A |
| NAT-A3 | Approach never says a flight level. `spokenAltitude` takes feet only, so above the field's transition altitude (5,000 feet at Frankfurt, 6,000 at Heathrow) it says "descend and maintain one two thousand" for FL120. Every other radar role already asks `field.FlightLevel`. Not a national rule but where it shows: North American transition altitudes are 18,000 feet and an approach rarely works that high. | A |
| NAT-A4 | Visibility is in statute miles ("less than one mile"). Outside the US and Canada it is metres below 5 km and kilometres above (as the METAR reports it). | B |
| NAT-A5 | No QNH with the first descent below the transition level. Doc 4444 has the altimeter setting with that clearance, and 7110.65 2-7-1 has it on first contact. Neither is said. | B, open |
| NAT-A6 | Safety alert (P3). "Make left three-sixty" is FAA. ICAO is "make a three sixty turn left". | C |
| NAT-A7 | Frequency words (F1). | A |

### Center

| ID | Finding | Sev |
|---|---|---|
| NAT-C1 | Center had no country for itself. Its station is a centre ident (`CZYZ`, `EDGG`) with no airport record, and its one existing check reads the *destination's* country. **Decided 15 November 2026:** the station carries its country. navdata gives each facility the country most of the airports under its boundary publish (its whole column, so an upper centre counts the fields beneath it), routing copies it onto `StationView.Country`, and `StationView.Standard()` is what Center and Oceanic say their words under. Nothing reads it off the identifier. | A, done |
| NAT-C2 | "Radar contact" is now "identified"; "climb/descend and maintain" is "climb to" / "descend to" with feet on an altitude, and the UK's "climb flight level" with no "to". "Cross X at and maintain" is ICAO's "descend to reach (level) by X" and the UK's "descend (level), to be level by X". Still FAA everywhere: "deviations left and right of course approved" (ICAO "deviation (n) miles left of track approved") and "expect descent in (n) miles". | A, mostly done |
| NAT-C3 | "Verify using two niner niner two as your altimeter setting" (5-2-15). Above the transition level outside North America the setting is standard, 1013 hPa. Now "check altimeter setting and confirm level" under ICAO and the UK. | B, done |
| NAT-C4 | Frequency words (F1). | A, done |
| NAT-C5 | Center decides a flight level from a fixed 18,000-foot floor, which is North America's transition altitude. Europe's are mostly 3,000 to 7,000 feet, so a centre there assigning 12,000 says "one two thousand feet" where it should say "flight level one two zero". atc.dat publishes a `TRANSITION_ALT` on facilities and navdata already reads it into `Facility.TransitionAltFt`; carrying it onto the station is the fix, alongside the country. | A, open |

### Oceanic

| ID | Finding | Sev |
|---|---|---|
| NAT-O1 | Oceanic is worked by whoever owns the FIR: New York and Anchorage to the FAA's order, Gander to Canada's, Shanwick to the UK's, Santa Maria, Reykjavik, Bodo and Auckland to ICAO's. The built-in table now names each area's state (`oceanic-v2`). It is written rather than counted, because the rectangles reach islands that belong to another state. | B, done |
| NAT-O2 | Climb and descend wording (D1) and frequency words (F1), HF included. | A, done |

### Not national, recorded so they are not mistaken for one

- Metric levels. China, Russia and Mongolia assign levels in metres. A
  controller there says "climb to eight thousand nine hundred metres". Nothing
  in this console holds metric levels. Recorded, not scheduled.
- QFE. A few states still give QFE for approach. Not modelled.
- National language. The voice accent already follows the country
  (`transmission.AccentOf`). The words are English everywhere, which is
  Annex 10's international default.

## Milestones

Ordered so each lands on its own and the first ones cover the most flying.

- **N1 — one answer to "whose rules".** `contract.Standard` and
  `contract.StandardOf(country)`, and `FrequencyHz.SpokenUnder(Standard)`.
  Delivery's profile and Approach's `unitedStates` read the shared answer
  instead of their own parse. Center's waits on C1.
- **N2 — frequencies (F1, F2).** Every airport role says its channels under
  the field's standard, and the readback check reads "decimal" as it reads
  "point".
- **N3 — identification (P1, A1).** "Identified" / "not identified" under ICAO
  and UK, in the transmission and in the answer sheet.
- **N4 — levels (D1, P2, A2, A3).** Climb, descend and maintain said the
  state's way in Delivery, Departure and Approach, with feet on an ICAO
  altitude, and Approach saying flight levels above the transition altitude.
- **N5 — wind (T1).** Tower's and Approach's wind under ICAO and UK.
- **N6 — Approach visibility (A4).**
- **N7 — the option (T2).** Not offered outside the FAA.
- **N8 — Center and Oceanic (C1–C4, O1–O2).** The station carries its
  country, from navdata through routing.
- **N9 — a centre's transition altitude (C5).** Carried the same way.
- **Open, to be verified before being built:** D3 start-up, G1 push, T3 runway
  heading, P3/A6 avoiding action, A5 QNH on descent, C3 standard setting, and
  Canada's own climb wording. NAV CANADA's MANOPS is not public. The existing
  Canadian wording was flown and kept, and is not changed on a guess.

## Status

| Milestone | State |
|---|---|
| N1 | done: `contract.StandardOf`, `Airport.Standard`, `FrequencyHz.SpokenUnder`. Delivery's profile and Approach's visual expectation read it. Center's two Canadian checks read it for the destination, as before. |
| N2 | done in Delivery, Ground, Tower, Departure and Approach, and in each one's answer sheet. `atc/readback` reads "decimal". |
| N3 | done in Departure and Approach. |
| N4 | done in Delivery (the clearance records its `Standard`, so a correction or a repeat uses the same words), Departure and Approach. |
| N5 | done in Tower and Approach. |
| N6 | done. |
| N7 | done: an option request outside the FAA is cleared as a touch and go. Canada keeps the option until its wording is verified. |
| N8 | done: `navdata.PlaceFacilities` (parser v20), oceanic table v2, `StationView.Country` filled at every position routing publishes. A handoff delivered to a position the aircraft is not under (`activation` falls back to a bare station) has no country and keeps the old wording. |
| N9 | open. |

Each finding has a test that pins its wording under each standard
(`national_internal_test.go` in the role, and
`TestAUKClearanceClimbsWithNoToBeforeAFlightLevel` end to end). No fixture
before this pass named a country other than Canada, the US, China or Korea,
and only one assertion moved: Japan's vectored clearance, which said
"climb and maintain" and now says "climb to".

Not yet flown. Everything above is compile and test evidence. It has not been
heard in the simulator at a European or UK field.
