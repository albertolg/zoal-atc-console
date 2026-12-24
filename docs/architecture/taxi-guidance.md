# Follow the greens: the taxi route lit in the cockpit

Issue #1041. Once Ground has cleared an aircraft along a taxi route and the
pilot has read it back, the cockpit lights it as green lead-on lights with a
red stop bar where the aircraft holds short.

## Decisions

Taken on the issue, 27 November:

1. **Lit after readback**, not on issue. The lights repeat the instruction,
   and an instruction not yet read back may still be corrected.
2. **Scenery drift is the pilot's call.** The console draws the route from its
   own install's apt.dat, and a pilot with other scenery has other pavement.
   The frame names the scenery the route came from; the plugin has a setting,
   and its default lights the route whatever scenery the pilot has.
3. **Only the stretch ahead is lit**, as real lead-on lights are. The cockpit
   works out where the aircraft is along the route.
4. **Human pilots only, drawn by the plugin.** Each cockpit lights its own
   route, so two pilots at one field each see their own greens and nobody
   else's. The console's own AI cockpits never declare the capability and are
   sent nothing.

## Shape

The route is a projection of Ground's state, the way a menu and a plan are
(`contract.Guides`, `contract.Guidance`). It commits nothing and decides
nothing.

```text
Ground state ──Guidance(turn)──▶ runtime ──controller-guidance──▶ guidance.Carrier
                                                     │ taxi_route_v1 only
                                                     ▼
                                     plugin-egress-<flight> ──▶ gateway ──▶ cockpit
```

- After every turn a role decides, and whenever the cockpit asks for its menu,
  the runtime reads the role's guidance and publishes it on
  `controller-guidance`. Only roles implementing `contract.Guides` publish:
  Ground. An empty guidance is published too, because it is how lights the
  station lit go out.
- `internal/guidance` carries each one to the flight's egress stream as a
  `taxi_route` frame, only when the client's hello declared `taxi_route_v1`.
- The frame carries the station and its state version (`rev`). A cockpit
  replaces its route with a newer one from any station, ignores one from the
  same station older than the one it shows, and treats an empty one as the
  lights going out only when it comes from the station whose route is lit.

## What Ground lights

`ground.Guidance` lights `State.Taxi` when it has been read back and is not
held unspoken. The route runs from where the taxi was given along `Path` and
stops at the first hold for the runway it holds short of, which carries the
stop bar. A taxi to a runway ends on that runway's hold, which is a stop bar
too. A route through a node the diagram no longer has is not lit.

The lights go out when:

- the aircraft is lent to Tower to cross a runway (Tower clears it in words;
  the rest of the taxi is lit once it is said again and read back);
- it is handed to Tower at the departure end;
- it is told to hold position behind traffic, until "continue taxi";
- the taxi is completed or withdrawn, or the session ends.

## The frame

```json
{"type":"taxi_route","rev":7,"station":"CYOW_GND","route_id":"tx-1","airport":"CYOW",
 "destination_runway":true,
 "points":[{"lat_deg":45.3225,"lon_deg":-75.6692},
           {"lat_deg":45.3230,"lon_deg":-75.6680,"hold_short":"14"}],
 "taxiways":["A","B"],"destination":"14","scenery":"Global Airports"}
```

It nests, as the traffic frame does, and may for the same reason: only a
client that declared the capability is sent it, and such a client reads the
points element by element. The envelope leads with `type`, its scalars come
before the arrays, and free text is last. The route is about twenty points,
well under 2 KB. `scenery` is `contract.Surface.Scenery`: the custom scenery
package's folder name, or `Global Airports`.

The cockpit owns everything about drawing it: rounding the corners (apt.dat
edges are straight node-to-node lines), spacing the lights, placing them on
the terrain, the window ahead of the aircraft, and the setting. The contract
on that side is `~/git/zoal-atc/docs/protocol.md`.
