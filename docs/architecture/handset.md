# The handset: working the radio from a phone

Status: design, 27 November 2026. Nothing here is built.

A pilot in cruise has hours with almost nothing to do and one thing they must
not miss: the frequency change at a sector boundary, a level change, or a
reminder that ends with the handoff being cancelled. Today the only way to hear
or answer a controller is to sit at the simulator. The **handset** is a second
way to hold the same radio: a web page on the pilot's phone that hears what the
aircraft hears, shows the transcript and the pilot menu, and lets the pilot
answer by button, typing or voice.

It is a second handset on the aircraft's radio. It is not a second aircraft and
it is not a second way into a controller. Pairing a phone in a few seconds by
scanning a QR code, safely, also means closing the gap that lets anyone take
over anyone's flight, so that is designed here too.

## What SayIntentions does (researched 27 November 2026)

SayIntentions.AI is the nearest product. Its surfaces are a Windows desktop
client with simulator integrations, a web Pilot Portal for the account, and
"FlightLine" for briefing before a flight. I found no mobile app, no web client
to fly from, and no push-to-talk on a phone. Remote use goes through two
developer paths:

- **`flight.json`** at `http://localhost:43117/flightJSON`. This is a read-only
  local feed from the desktop client, reachable on the LAN and with CORS
  enabled for browser companion apps. It also contains the pilot's `api_key`.
- **SAPI** (`apipri.sayintentions.ai/sapi/`), in free preview, for subscribers
  only. Every call carries two credentials: `X-Developer-Key`, which names the
  app, and the pilot's `api_key`, which names whose active flight is used. The
  endpoints that matter here:
  - `sayAs` on `COM1`/`COM2`: the pilot transmits text, at most 255 characters.
  - `getCommsHistory` with `since_id` polling: the transcript.
  - `getCurrentFrequencies`, `getAirSpaceFrequencies` and `setFreq`: the
    radios, including tuning them.
  - `getTransponder` and `setTransponder`.
  - `acceptLastHandoff`: WILCO to a CPDLC transfer. If nobody accepts, the
    controller repeats the transfer by voice about 3 to 3.5 minutes later.
  - `setPause`.

For cruise there is an AI co-pilot that "handles radio communications". There
are also cabin crew with cruise-phase announcements. I found no wake-up call,
no phone notification and nothing about sleeping through cruise.

Linking a device to a flight works like this: the pilot's long-lived `api_key`
is the link, and the server finds the active flight from it. The docs describe
no pairing, no QR code, no login on the phone, no scope and no rotation. The
recommended way for a companion app to get the key is to read it from the
unauthenticated LAN feed.

What to take, and what to leave:

- **Take** the API surface. The handset needs SAPI's answer to every one of
  these questions: what was said, what am I tuned to, transmit, tune.
- **Take** the CPDLC idea of an explicit accept. Our pilot menu already offers
  it, and a menu readback is checked by fingerprint with no model involved.
- **Leave** the credential model. A key that never expires, has no scope,
  covers every flight and can be read off the LAN is exactly the gap below,
  made permanent.
- **Leave** the co-pilot that answers for you. Here the pilot answers, from
  wherever they are.

Sources: [SAPI docs](https://p2.sayintentions.ai/p2/docs/) and
[sayintentions.ai](https://www.sayintentions.ai). The help centre could not be
read: the Freshdesk site returned 404 and the knowledge base renders on the
client, so a statement here that something does not exist means it is not in
those two sources.

## The gap: today, the flight is whoever says it is

This is what the console does now:

1. **The aircraft leg has one shared token** (`-token`, `gateway.Config.Token`).
   Every installation presents the same bearer token. The token proves that a
   client was given the console's address. It does not say which client.
2. **The flight is whatever the hello names.** `connection.open` claims the
   lease for `hello.ClientID`, and the client declares that value itself.
3. **Takeover is a feature.** A connection arriving for an installation whose
   current holder has been silent for `ReconnectQuiet` (three seconds) takes the
   flight. That is right for the plugin's half-open redial. It also means that
   anyone holding the shared token and a victim's `client_id` gets the victim's
   flight. They get its egress, so they hear every reply. They can transmit on
   it. During any telemetry pause they evict the real pilot.
4. **The dashboard is all or nothing.** Its one credential is the operator's,
   and with no credential set it is open. It shows every transcript, position
   and clearance.

A phone makes this worse unless the design closes it. Pairing has to produce a
credential that is narrower than what exists today.

## Design

### Two credentials, neither shared

**Installation secret (the aircraft proves who it is).** This is additive and
negotiated:

- A client that declares the capability `installation_auth_v1` in its hello is
  sent `enrol` once, carrying a 256-bit random secret. The console stores only
  its SHA-256, under `installation:<client_id>`. The first connection binds the
  installation to the secret (trust on first use), and the plugin stores the
  secret beside its config.
- After that, the client sends `X-Zoal-Installation: <client_id>:<secret>` on
  the upgrade. The gateway checks it before `claim`.
- **An installation that has a bound secret cannot be claimed without it.** That
  includes the three-second takeover, which only a connection presenting the
  secret may perform. This closes the hijack for every upgraded client on the
  day it upgrades, and costs nothing for clients that are not upgraded.
- An installation that has never bound a secret behaves as it does today. The
  operator setting `-require-installation-auth` refuses those as well, once the
  fleet has upgraded.
- If a pilot loses the secret (reinstall, new PC), recovery is "forget this
  installation". An operator does it on the console, or the pilot does it from
  a paired handset. A connection never re-enrols itself, because a re-enrolment
  that anyone could trigger is the hijack again.

The secret goes in a header, not the hello, so it is checked before a WebSocket
exists. Like the bearer token, it relies on TLS being terminated in front of
the console. A signed challenge (Ed25519) would keep the secret off the wire,
but it means putting a signature library in the C++ plugin. The open question
below asks whether that is worth it.

**Device token (the phone proves it was paired).** This is an opaque 256-bit
random value, held only as a hash under `device:<hash>` →
`{device_id, installation_id, scopes, created, last_seen, label}`.

- It is set as an `HttpOnly; Secure; SameSite=Strict` cookie scoped to
  `/handset`. It is never put in `localStorage` and never put in a URL.
- It is bound to the **installation**, not to a flight. This is what makes
  "current/future flight" work. "New flight" starts a new conversation and the
  phone follows, because the handset always acts on whatever flight the
  installation's lease holds now. If the aircraft is not connected, the handset
  says so and does nothing.
- It expires after 30 days without use. The cockpit panel and the handset both
  list paired devices and can revoke them, and a revocation takes effect on the
  next request.

### Pairing with a QR code

The cockpit starts the pairing and the cockpit approves it. The phone proves it
can see the screen, and the pilot proves that this is the phone they meant.

```text
cockpit panel                   console                          phone
-------------                   -------                          -----
"Pair a phone"  --gui_request pair_device-->
                                mint code: 128-bit random,
                                single use, 120 s, stored
                                hashed under pairing:<hash>
                                -> {installation, flight
                                   session it was minted in}
                <--gui_response {qr_url}--
draws QR of
https://atc.zoal.app/handset#p=<code>
                                                                 scans; page reads the
                                                                 fragment, clears it from
                                                                 history
                                <--POST /handset/pair {code}--
                                GETDEL pairing:<hash>
                                (one winner, atomically)
                                create device as *pending*,
                                pick a 2-digit match number
                <--gui_event pair_pending {label, NN}--
shows "iPhone · Safari  [NN]
Approve / Deny"                 --200 {pending, NN}------------>  shows "NN, approve in
                                                                 the cockpit"
pilot approves --gui_request pair_approve-->
                                device active, cookie
                                issued on the phone's
                                next poll                ------>  radio opens
```

Why each piece is there:

- **The code goes in the URL fragment** (`#p=`), so it never reaches a server
  log, a proxy or a `Referer` header. It is 128 bits and good for 120 seconds,
  and `GETDEL` makes redemption single use even when two consoles race for it.
- **The cockpit must approve, and the match number must agree.** Flight sim
  pilots stream their screens. A QR code on a Twitch stream can be scanned by
  every viewer inside 120 seconds, and single use only decides which viewer
  wins. Making the pilot approve "iPhone · Safari 47" in the cockpit, with 47
  also shown on their own phone, means a scan alone gets nothing. This is the
  pattern of Bluetooth numeric comparison and of every "approve this sign-in on
  your other device" prompt.
- **The cockpit panel is the root of trust because it is attributed to the
  socket.** A `gui_request` carries no flight ID: it belongs to the connection it
  arrived on, and once installation secrets exist that connection is the
  installation. So "pair a phone to the aircraft this panel is in" is true by
  construction, as it is for every other panel action.
- **There is no account system.** The installation is the identity, and the
  console has no users table. If one is ever wanted (one pilot, two PCs),
  pairing a phone to several installations is a list on the device record. It
  does not need a login.

### What the handset is, inside the console

It is a new leg beside the gateway, `internal/handset`, mounted at `/handset`
(the page) and `/handset/v1/...` (its API). Like the gateway, it decides
nothing.

- **It holds no lease and never writes to the aircraft's socket.** The flight
  stays the aircraft's. The handset is a reader and a source of pilot turns, so
  it cannot evict the plugin and the plugin cannot evict it.
- **What it reads** is the per-flight projections that already exist, never
  through a consumer group (the same rule as the dashboard):
  - the conversation record, with overheard lines (the party line);
  - the pilot menu on `controller-menu`;
  - the flight projection: the radios as last observed, and connectedness.
  
  These go to the phone over one WebSocket or SSE connection to any console
  behind the load balancer.
- **What it writes** is a pilot turn, entered exactly where the panel's typed and
  menu turns enter: one `stt.completed` with `Source: handset`, the per-flight
  ordinal from the shared `turn.Order`, the menu key on
  `Transcript.Selection`, and the radio fact from the flight projection at the
  moment the button went down. Routing, the frequency gate and every controller
  are unchanged. A handset turn is a typed turn that arrived by a different road.
- **Push-to-talk on the phone.** This holds the channel through
  `frequency.Occupancy` from button down to transcript, the same as a cockpit
  push-to-talk (#1102), so an AI pilot does not key up over it.
- **Voice is transcribed on the phone, never on the console.** The order of
  preference:
  1. whisper.cpp compiled to WebAssembly with the `tiny.en` or `base.en` model,
     using the same `stt_context` prompt the cockpit gets.
  2. The browser's own `SpeechRecognition`, which on iOS sends the audio to
     Apple. It is offered only with that said on the button.
  
  Either way, the recording never reaches the console, as it does not today.
- **Replies are spoken on the phone.** The page voices the controller's
  `Spoken` text with the station's voice number. The first cut uses the
  platform's `speechSynthesis` with an accent-matched system voice. Later,
  kokoro-js (Kokoro v1.0 on WebGPU/WASM, the same 54 speakers in the same order)
  makes the phone sound like the cockpit.

### The one change in shared machinery: who heard it

A controller believes a pilot heard a transmission only when `speak_ack` is
`ok`. In cruise with the handset, the cockpit may play to an empty room and say
`ok`. Or it may fail, while the pilot hears it on the phone.

The proposal is that, while a handset is **attached** (connected, with audio on),
the phone also acknowledges playback (`handset.played`). The delivery result
becomes `ok` when **either** the cockpit or an attached handset played the
transmission within the delivery window. Every role restarts its readback clock
on the delivery result already, so the roles do not change. This lives in
`internal/transmission` and is the cross-cutting part of this design.

The frequency check does not change. A reply still goes only where the aircraft
is tuned, as observed.

### Retuning from a phone: the open problem

Most of what a cruise pilot is told is "contact Montreal Centre 132.45". A
handset that cannot retune the radio makes the pilot walk back to the simulator
for every sector, and that is the feature. The frequency gate reads observed
telemetry and must keep doing so, so the console cannot simply believe the
phone. There are three options:

| Option | What it costs |
|---|---|
| **A. Plugin applies a tune request.** An additive capability `remote_tune_v1`. The console sends `tune_request {com, frequency_hz, request_id}` only to a client that declared it, and only for a device with the `tune` scope. The plugin applies it only if the pilot has "allow phone to tune radios" switched on in the sim. The next telemetry frame is the evidence, so routing and the gate are unchanged. | A frame that writes to the simulator. Today the rule is "no frame here can write a dataref" (`read_dataref` is read only). This is the first exception, limited to COM active/standby and maybe the transponder code. Needs a zoal-atc PR. |
| **B. The handset only shows the frequency.** It shows the frequency with a large "tuned" checklist and does nothing else. | No protocol change. The pilot still has to walk to the sim at every handoff, so the cruise use case is not met. |
| **C. Believe the phone.** While attached, the phone's declared radio is the radio fact. | It breaks "frequency gates addressability from observed facts". The sim's radio would disagree with what the console thinks, and the next telemetry frame would contradict it. Rejected. |

The recommendation is **A**, with the pilot switching it on in the cockpit and
the scope granted at pairing. SayIntentions' `setFreq` and `setTransponder`
show that pilots expect this.

### Waking the pilot

A page in a locked phone does not run. Notifications are what make "walk away
in cruise" work.

- **Web Push** to the installed home-screen app (iOS 16.4 and later, Android) for
  any transmission addressed to the flight, and for any readback reminder. The
  notification says "Montreal Centre is calling AC21". It never says what was
  said, because the push services are a third party.
- This is the console's **second outbound call**, after SimBrief. It goes to
  Apple and Google push endpoints and carries VAPID-signed, encrypted payloads.
  It should be switched off by a flag the way `-flight-plans=false` is, and the
  open question below asks whether it should be on.
- **Missed calls.** Controllers already remind on an unanswered readback. A
  handoff nobody acknowledged is the case SayIntentions handles by repeating on
  voice after 3 minutes. Each role decides for itself what happens to an
  unanswered handoff in cruise. That is not this design's, and goes to each
  role's hardening document.

Playing audio on a locked iPhone is unreliable for a web page. If that turns out
to matter in practice, the later step is a thin native shell (Capacitor) around
the same page, for background audio and native push. The protocol does not
change.

### The page

The page is built from the dashboard's frontend toolchain
(`internal/web/view/frontend`) and is a separate bundle. **It is not the
dashboard.** A paired phone sees one flight, and the dashboard's credential
never reaches a phone. It has one screen:

- **Top:** the active and standby frequency, the station's spoken name, and the
  squawk.
- **Middle:** the transcript of this flight, with overheard lines dimmed.
- **Bottom:** the pilot menu as large buttons, and below it hold-to-talk and a
  text box.

The handoff instruction gets one large "Tune 132.45" button, under option A.
Everything else is in the cockpit.

## Milestones

1. **H1, installation secrets.** Add `installation_auth_v1`, `enrol`, the
   upgrade header, and refuse an unauthenticated takeover of a bound
   installation. This closes the hijack, is useful without any phone, and needs
   PRs in both repos.
2. **H2, pairing.** Add `pair_device`, `pair_approve` and `pair_pending` in the
   panel, the redeem endpoint, device records, revocation, and the cockpit page's
   QR code (zoal-atc).
3. **H3, a handset that listens.** The page, the transcript, the radios, the
   menu, typed turns, and turns from menu presses.
4. **H4, a handset that talks.** Push-to-talk with occupancy, whisper-wasm,
   speech synthesis, and `handset.played` in delivery results.
5. **H5, retuning** (option A, if chosen) and **web push** (if chosen).

## Open decisions

1. **Secret or signature for the installation:** a bearer secret over TLS (cheap
   in C++), or Ed25519 challenge-response (no secret on the wire, needs a crypto
   library in the plugin)? The recommendation is the secret now, with a hello
   that can carry a key type later.
2. **Retuning:** option A (the first frame that writes to the simulator, limited
   to COM and squawk, switched on in the cockpit) or B?
3. **Web push:** accept a second outbound dependency, off by flag, or ship
   without notifications and keep the phone awake?
4. **Delivery rule:** "the cockpit or an attached handset played it" means `ok`.
   Is that right, or should an attached handset be the only one that counts
   while it is attached? In cruise the cockpit speaker may play to an empty
   room.
5. **Dashboard:** it stays operator-only. Should it now refuse to start open on
   a network address, rather than only warning?
