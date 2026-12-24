import {useEffect, useMemo, useRef, useState} from "react";

import {RadarMap} from "./RadarMap";
import {procedureLabel, vectorLabel} from "./RouteLayer";
import {inkOf} from "./types";
import type {FlightLineView, PositionView, PositionsView, RouteView, TrafficView} from "./types";

// The X-Plane plugin's newest release. GitHub's /releases/latest always
// redirects to the most recent one, so the link never needs updating.
const PLUGIN_RELEASE = "https://github.com/x-z7a/zoal-atc/releases/latest";

// The board is about flights, not positions: every aircraft on the radar, a
// search to find one, a few pinned beside the map, and one opened with
// everything it said and was told and the flight it is on. Read-only: the
// page follows streams and never touches controller work.

const PINS_KEY = "atc.dashboard.pins";
const OPEN_KEY = "atc.dashboard.pinsOpen";
const HEARD_KEY = "atc.dashboard.overheard";
const RESULTS_SHOWN = 12;

// A pin remembers the callsign it was pinned under, so a flight that has left
// the radar is still named on its card.
interface Pin {
  id: string;
  callsign?: string;
}

export function DashboardApp() {
  const [view, setView] = useState<PositionsView | null>(null);
  const [error, setError] = useState<string>("");
  const [plane, setPlane] = useState<string>("");
  const [focus, setFocus] = useState(0);
  const [query, setQuery] = useState("");
  const [pins, setPins] = useState<Pin[]>(() => recalled<Pin[]>(PINS_KEY, []));
  const [open, setOpen] = useState<Record<string, boolean>>(() => recalled(OPEN_KEY, {}));

  useEffect(() => {
    // The board is pushed as it changes; the browser reconnects by itself if
    // the stream drops, and sends the dashboard credential it already holds.
    const source = new EventSource("/v1/dashboard/positions/stream");
    source.addEventListener("positions", (message) => {
      setView(JSON.parse((message as MessageEvent<string>).data) as PositionsView);
      setError("");
    });
    source.addEventListener("error", (message) => {
      const data = (message as MessageEvent<string>).data;
      setError(data ? String(JSON.parse(data).error ?? data) : "stream reconnecting");
    });
    return () => source.close();
  }, []);

  const positions = view?.positions ?? [];
  const aircraft = view?.aircraft ?? [];
  const byID = useMemo(() => new Map(aircraft.map((a) => [a.id, a])), [aircraft]);
  const pinnedIDs = useMemo(() => new Set(pins.map((p) => p.id)), [pins]);
  const selected = byID.get(plane);
  const route = useRoute(flightOf(selected));

  const savePins = (next: Pin[]) => {
    setPins(next);
    keep(PINS_KEY, next);
  };
  const togglePin = (a: TrafficView) => {
    if (pinnedIDs.has(a.id)) {
      savePins(pins.filter((p) => p.id !== a.id));
      return;
    }
    savePins([...pins, {id: a.id, callsign: callsignOf(a, positions)}]);
    toggleOpen(a.id, true);
  };
  const toggleOpen = (id: string, to?: boolean) => {
    const next = {...open, [id]: to ?? !open[id]};
    setOpen(next);
    keep(OPEN_KEY, next);
  };
  const show = (id: string) => {
    setPlane(id);
    setFocus((n) => n + 1);
  };

  return (
    <div className="board">
      <header className="board__head">
        <h1 className="board__title">
          ZOAL <span>radar</span>
        </h1>
        <Search
          query={query}
          onQuery={setQuery}
          aircraft={aircraft}
          positions={positions}
          pinned={pinnedIDs}
          onPick={(id) => {
            show(id);
            setQuery("");
          }}
          onPin={togglePin}
        />
        <div className="board__meta">
          <span className="legend legend--ours">pinned</span>
          <span className="legend legend--pax">pilot</span>
          <span className="legend legend--ai">AI traffic</span>
          <span className="legend legend--other">other traffic</span>
          <a className="board__docs" href="https://x-z7a.github.io/zoal-atc/" target="_blank" rel="noreferrer" title="Quick start, how to work ATC, and what it does not do">
            Docs
          </a>
          <a
            className="board__download"
            href={PLUGIN_RELEASE}
            target="_blank"
            rel="noreferrer"
            title="The ZOAL ATC X-Plane plugin, latest release (macOS, Windows, Linux)"
          >
            Download plugin
          </a>
          <span className={error ? "board__status board__status--down" : "board__status"}>
            {error ? `no data: ${error}` : view ? `updated ${clock(view.generated_at)}Z` : "loading"}
          </span>
        </div>
      </header>

      <main className="board__body">
        <RadarMap
          positions={positions}
          aircraft={aircraft}
          pinned={pinnedIDs}
          selectedPlane={plane}
          focus={focus}
          route={route}
          onSelectPlane={(id) => setPlane(id === plane ? "" : id)}
        />

        <aside className="pins" aria-label="pinned flights">
          <div className="pins__label">
            Pinned · {pins.length} <span>· {aircraft.length} aircraft on radar</span>
          </div>
          {pins.length === 0 && (
            <p className="pins__empty">Nothing pinned. Pin a flight from search or from its details to keep it here.</p>
          )}
          {pins.map((pin) => (
            <PinCard
              key={pin.id}
              pin={pin}
              aircraft={byID.get(pin.id)}
              positions={positions}
              open={pin.id in open && open[pin.id]}
              selected={pin.id === plane}
              onToggle={() => toggleOpen(pin.id)}
              onShow={() => show(pin.id)}
              onUnpin={() => savePins(pins.filter((p) => p.id !== pin.id))}
            />
          ))}
        </aside>

        {selected && (
          <FlightDrawer
            aircraft={selected}
            positions={positions}
            route={route}
            pinned={pinnedIDs.has(selected.id)}
            onPin={() => togglePin(selected)}
            onClose={() => setPlane("")}
          />
        )}
      </main>
    </div>
  );
}

// Search finds a flight by anything it is known by: callsign, type, where it
// is from and going, its squawk, or the position working it.
function Search({
  query,
  onQuery,
  aircraft,
  positions,
  pinned,
  onPick,
  onPin,
}: {
  query: string;
  onQuery: (q: string) => void;
  aircraft: TrafficView[];
  positions: PositionView[];
  pinned: Set<string>;
  onPick: (id: string) => void;
  onPin: (a: TrafficView) => void;
}) {
  const q = query.trim().toLowerCase();
  const results = useMemo(() => {
    if (!q) {
      return [];
    }
    return aircraft
      .filter((a) => {
        const working = workingOf(a, positions);
        const said = [callsignOf(a, positions), a.type, a.origin, a.destination, a.squawk, flightOf(a), working?.id, working?.facility];
        return said.some((s) => s && s.toLowerCase().includes(q));
      })
      .sort((a, b) => Number(b.participant) - Number(a.participant))
      .slice(0, RESULTS_SHOWN);
  }, [q, aircraft, positions]);
  return (
    <div className="search">
      <label htmlFor="flight-search" className="visually-hidden">
        Search flights
      </label>
      <input
        id="flight-search"
        className="search__input"
        type="search"
        placeholder="Search callsign, airport, squawk, type…"
        autoComplete="off"
        value={query}
        onChange={(event) => onQuery(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            onQuery("");
          } else if (event.key === "Enter" && results.length > 0) {
            onPick(results[0].id);
          }
        }}
      />
      {q && (
        <div className="search__results" role="listbox" aria-label="matching flights">
          <div className="search__count">
            {results.length === 0 ? "No flight matches." : `${results.length} match${results.length === 1 ? "" : "es"}`}
          </div>
          {results.map((a) => {
            const working = workingOf(a, positions);
            const on = pinned.has(a.id);
            return (
              <div key={a.id} className="result">
                <button type="button" className={`result__pick row--${inkOf(a)}`} onClick={() => onPick(a.id)}>
                  <span className="dot" aria-hidden="true" />
                  <strong>{callsignOf(a, positions) || a.id.slice(0, 8)}</strong>
                  <span className="result__sub">
                    {a.type || "—"} · {a.origin || "?"}→{a.destination || "?"} · {level(a)}
                  </span>
                  {working && <span className={`tag tag--${working.role}`}>{working.id}</span>}
                </button>
                <button
                  type="button"
                  className={on ? "pin-btn pin-btn--on" : "pin-btn"}
                  onClick={() => onPin(a)}
                  aria-label={`${on ? "Unpin" : "Pin"} ${callsignOf(a, positions) || a.id}`}
                  aria-pressed={on}
                >
                  <PinIcon filled={on} />
                </button>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

// PinCard is one pinned flight: a line when folded, and opened, who is
// working it and the last thing said.
function PinCard({
  pin,
  aircraft,
  positions,
  open,
  selected,
  onToggle,
  onShow,
  onUnpin,
}: {
  pin: Pin;
  aircraft?: TrafficView;
  positions: PositionView[];
  open: boolean;
  selected: boolean;
  onToggle: () => void;
  onShow: () => void;
  onUnpin: () => void;
}) {
  const route = useRoute(open ? flightOf(aircraft) : "");
  const name = (aircraft && callsignOf(aircraft, positions)) || pin.callsign || pin.id.slice(0, 8);
  const working = aircraft ? workingOf(aircraft, positions) : undefined;
  const recent = (route?.conversation ?? []).filter((l) => !l.overheard).slice(-3);
  return (
    <article className={`pin pin--${working?.role ?? "none"}${selected ? " pin--on" : ""}`}>
      <div className="pin__head">
        <button type="button" className="pin__toggle" onClick={onToggle} aria-expanded={open}>
          <span className={open ? "chev chev--open" : "chev"} aria-hidden="true">›</span>
          <span className="pin__name">
            <span className={`row--${aircraft ? inkOf(aircraft) : "other"}`}>
              <span className="dot" aria-hidden="true" />
              <strong>{name}</strong>
            </span>
            <span className="pin__type">{aircraft?.type || ""}</span>
          </span>
          <span className="pin__sub">
            {aircraft
              ? `${aircraft.origin || "?"} → ${aircraft.destination || "?"} · ${level(aircraft)} · ${Math.round(aircraft.gs_kts)} kt`
              : "not on the radar"}
          </span>
        </button>
        <button type="button" className="icon-btn" onClick={onShow} disabled={!aircraft} aria-label={`Show ${name}`} title="Show on the map">
          ◎
        </button>
        <button type="button" className="icon-btn icon-btn--pin" onClick={onUnpin} aria-label={`Unpin ${name}`} title="Unpin">
          <PinIcon filled />
        </button>
      </div>
      {open && aircraft && (
        <div className="pin__body">
          <div className="pin__working">
            <span>{working ? working.id : "nobody working it"}</span>
            <span>{working ? mhz(working.frequency_hz) : ""}</span>
          </div>
          <dl className="pin__facts">
            <div><dt>sqk</dt><dd>{aircraft.squawk || "—"}</dd></div>
            <div><dt>trk</dt><dd>{heading(aircraft.trk)}</dd></div>
            <div><dt>next</dt><dd>{aircraft.next || "—"}</dd></div>
          </dl>
          {recent.length > 0 && (
            <ol className="pin__said">
              {recent.map((l, i) => (
                <li key={`${l.at}${i}`} className={`line--${l.kind}`}>
                  <span className="line__who">{l.kind === "atc" ? "ATC" : "PLT"}</span>
                  <span className="pin__text">{l.text}</span>
                </li>
              ))}
            </ol>
          )}
        </div>
      )}
    </article>
  );
}

type Tab = "talk" | "flight";

// FlightDrawer is one aircraft opened: everything it said and was told on
// every position, and the flight it is on.
function FlightDrawer({
  aircraft,
  positions,
  route,
  pinned,
  onPin,
  onClose,
}: {
  aircraft: TrafficView;
  positions: PositionView[];
  route: RouteView | null;
  pinned: boolean;
  onPin: () => void;
  onClose: () => void;
}) {
  const [tab, setTab] = useState<Tab>("talk");
  const working = workingOf(aircraft, positions);
  const flight = positions.flatMap((p) => p.flights ?? []).find((f) => f.id === flightOf(aircraft));
  const name = callsignOf(aircraft, positions) || aircraft.id.slice(0, 10);
  const kind = aircraft.participant
    ? aircraft.connected
      ? "connected pilot"
      : "pilot, not connected"
    : aircraft.simulated
      ? "AI aircraft, flown by the console"
      : "other traffic";
  return (
    <section className={`drawer drawer--plane drawer--${working?.role ?? "none"}`} aria-label={name}>
      <div className="drawer__title">
        <div>
          <h2>{name}</h2>
          <p>
            {aircraft.type || flight?.type || "unknown type"}
            {route?.telephony ? ` · “${route.telephony}”` : ""}
          </p>
          <p className={`row--${inkOf(aircraft)} drawer__kind`}>{kind}</p>
        </div>
        <div className="drawer__actions">
          <button type="button" className={pinned ? "pin-toggle pin-toggle--on" : "pin-toggle"} onClick={onPin} aria-pressed={pinned}>
            <PinIcon filled={pinned} /> {pinned ? "Pinned" : "Pin"}
          </button>
          <button type="button" className="drawer__close" onClick={onClose} aria-label="close">
            ×
          </button>
        </div>
      </div>

      <div className="tabs" role="tablist">
        {(
          [
            ["talk", `Conversation${route?.conversation?.length ? ` · ${route.conversation.length}` : ""}`],
            ["flight", "Flight"],
          ] as [Tab, string][]
        ).map(([id, label]) => (
          <button key={id} type="button" role="tab" aria-selected={tab === id} className={tab === id ? "tab tab--on" : "tab"} onClick={() => setTab(id)}>
            {label}
          </button>
        ))}
      </div>

      {tab === "talk" && <FlightTalk aircraft={aircraft} route={route} />}
      {tab === "flight" && (
        <>
          <div className={`now now--${working?.role ?? "none"}`}>
            <div className="now__label">working now{working ? ` · ${working.role}` : ""}</div>
            <div className="now__station">
              <span>{working ? working.id : "nobody"}</span>
              <span>{working ? mhz(working.frequency_hz) : ""}</span>
            </div>
            {flight && <div className="now__tuned">tuned to {mhz(flight.frequency_hz)}</div>}
          </div>
          <dl className="facts">
            <div><dt>level</dt><dd>{level(aircraft)}</dd></div>
            <div><dt>speed</dt><dd>{Math.round(aircraft.gs_kts)} kt</dd></div>
            <div><dt>track</dt><dd>{heading(aircraft.trk)}</dd></div>
            <div><dt>squawk</dt><dd>{aircraft.squawk || flight?.squawk || "—"}</dd></div>
            <div><dt>position</dt><dd>{aircraft.lat.toFixed(3)}, {aircraft.lon.toFixed(3)}</dd></div>
            {flight?.airport && <div><dt>nearest field</dt><dd>{flight.airport}</dd></div>}
          </dl>
          {route && <RoutePanel route={route} />}
          <Custody conversation={route?.conversation ?? []} positions={positions} aircraft={aircraft} />
        </>
      )}
    </section>
  );
}

// FlightTalk is the flight's whole conversation, a divider wherever it moved
// to another position or channel.
function FlightTalk({aircraft, route}: {aircraft: TrafficView; route: RouteView | null}) {
  const [heard, setHeard] = useState<boolean>(() => recalled(HEARD_KEY, true));
  const lines = (route?.conversation ?? []).filter((l) => heard || !l.overheard);
  const box = useRef<HTMLDivElement>(null);
  const last = lines.length ? lines[lines.length - 1].at + lines[lines.length - 1].text : "";
  useEffect(() => {
    // The log's own scroll, never the page's.
    const element = box.current;
    if (element) {
      element.scrollTop = element.scrollHeight;
    }
  }, [last]);
  if (!flightOf(aircraft)) {
    return <p className="panel__empty">Not a flight the console talks to: no conversation.</p>;
  }
  if (!route) {
    return <p className="panel__empty">Loading…</p>;
  }
  let channel = "";
  return (
    <div className="flight-talk">
      <label className="flight-talk__toggle">
        <input
          type="checkbox"
          checked={heard}
          onChange={(event) => {
            setHeard(event.target.checked);
            keep(HEARD_KEY, event.target.checked);
          }}
        />
        show other aircraft on the frequency
      </label>
      {lines.length === 0 && <p className="panel__empty">Nothing said yet.</p>}
      <div className="talk talk--flight" ref={box}>
        {lines.map((line, index) => {
          const here = `${line.station ?? ""}|${line.frequency_hz ?? ""}`;
          const divide = !line.overheard && line.kind === "atc" && here !== channel;
          if (divide) {
            channel = here;
          }
          return (
            <div key={`${line.at}-${index}`}>
              {divide && (
                <div className={`talk__divider talk__divider--${line.role ?? "none"}`}>
                  <span className="talk__band" aria-hidden="true" />
                  <strong>{line.station || line.role || "ATC"}</strong>
                  <span>{mhz(line.frequency_hz)}</span>
                </div>
              )}
              <div className={`line line--${line.kind}${line.overheard ? " line--overheard" : ""}${line.kind === "atc" && !line.overheard && !line.delivered ? " line--unheard" : ""}`}>
                <span className="line__time">{clock(line.at)}</span>
                <span className="line__who">{who(line)}</span>
                <span className="line__text">{line.text}</span>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function who(line: FlightLineView): string {
  if (line.overheard) {
    return line.kind === "atc" ? `→${line.other || "?"}` : line.other || "OTHER";
  }
  return line.kind === "atc" ? "ATC" : "PILOT";
}

// Custody is every position the flight has talked to, in order, from the
// lines they said to it, with the one working it now and the one expecting it.
function Custody({conversation, positions, aircraft}: {conversation: FlightLineView[]; positions: PositionView[]; aircraft: TrafficView}) {
  const seen = new Map<string, FlightLineView>();
  for (const line of conversation) {
    if (line.kind === "atc" && !line.overheard && line.station && !seen.has(line.station)) {
      seen.set(line.station, line);
    }
  }
  const working = workingOf(aircraft, positions);
  const expecting = positions.find((p) => p.expecting && (p.flights ?? []).some((f) => f.id === flightOf(aircraft)));
  if (seen.size === 0 && !expecting) {
    return null;
  }
  return (
    <div className="panel">
      <div className="panel__label">Positions</div>
      <ol className="custody">
        {[...seen.values()].map((line) => {
          const now = working && working.id.toLowerCase() === (line.station ?? "").toLowerCase();
          return (
            <li key={line.station} className={`custody__step custody__step--${line.role ?? "none"}${now ? " custody__step--now" : ""}`}>
              <span className="custody__dot" aria-hidden="true" />
              <span><strong>{line.station}</strong> {mhz(line.frequency_hz)}</span>
              <span className="custody__at">{now ? "now" : `${clock(line.at)}Z`}</span>
            </li>
          );
        })}
        {expecting && !seen.has(expecting.id) && (
          <li className={`custody__step custody__step--${expecting.role} custody__step--next`}>
            <span className="custody__dot" aria-hidden="true" />
            <span><strong>{expecting.id}</strong> {mhz(expecting.frequency_hz)}</span>
            <span className="custody__at">expecting</span>
          </li>
        )}
      </ol>
    </div>
  );
}

function PinIcon({filled}: {filled?: boolean}) {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill={filled ? "currentColor" : "none"} stroke="currentColor" strokeWidth="2" strokeLinejoin="round" aria-hidden="true">
      <path d="M9 3h6l-1 6 4 4H6l4-4z" />
      <path d="M12 13v8" fill="none" />
    </svg>
  );
}

// workingOf is the position working an aircraft now: one that has spoken to
// it, most recently active first, before one only expecting or listening.
function workingOf(a: TrafficView, positions: PositionView[]): PositionView | undefined {
  const id = flightOf(a);
  if (!id) {
    return undefined;
  }
  const with_ = positions.filter((p) => (p.flights ?? []).some((f) => f.id === id));
  const talking = with_.filter((p) => !p.expecting && !p.listening);
  const pick = (list: PositionView[]) => [...list].sort((x, y) => y.last_active.localeCompare(x.last_active))[0];
  return pick(talking) ?? pick(with_);
}

// callsignOf is what an aircraft is called: its own callsign, or for a
// participant whose track carries none, the flight's.
function callsignOf(a: TrafficView, positions: PositionView[]): string {
  if (a.callsign) {
    return a.callsign;
  }
  const id = flightOf(a);
  return positions.flatMap((p) => p.flights ?? []).find((f) => f.id === id)?.callsign ?? "";
}

function level(a: {alt_ft: number; on_ground: boolean}): string {
  if (a.on_ground) {
    return "on ground";
  }
  return a.alt_ft >= 18000 ? `FL${String(Math.round(a.alt_ft / 100)).padStart(3, "0")}` : `${Math.round(a.alt_ft / 100) * 100} ft`;
}

function levelFt(feet: number): string {
  return feet >= 18000 ? `FL${String(Math.round(feet / 100)).padStart(3, "0")}` : `${Math.round(feet / 100) * 100} ft`;
}

function heading(deg: number): string {
  return `${String(Math.round(deg) % 360).padStart(3, "0")}°`;
}

function mhz(hz?: number): string {
  return hz ? (hz / 1e6).toFixed(3) : "—";
}

function clock(iso: string): string {
  const at = new Date(iso);
  return Number.isNaN(at.getTime()) ? "" : at.toISOString().slice(11, 19);
}

// flightOf is the console flight a track is, where it is one.
function flightOf(a?: TrafficView): string {
  if (!a) {
    return "";
  }
  if (a.flight_id) {
    return a.flight_id;
  }
  return a.id.startsWith("participant:") ? a.id.slice("participant:".length) : "";
}

// useRoute follows one flight's route as the console pushes it: the vector it
// has now, the procedures it was cleared, where it has flown and what was
// said, each change as it is committed.
function useRoute(flightID: string): RouteView | null {
  const [route, setRoute] = useState<RouteView | null>(null);
  useEffect(() => {
    setRoute(null);
    if (!flightID) {
      return;
    }
    const source = new EventSource(`/v1/dashboard/flights/${encodeURIComponent(flightID)}/route/stream`);
    source.addEventListener("route", (message) => {
      setRoute(JSON.parse((message as MessageEvent<string>).data) as RouteView);
    });
    return () => source.close();
  }, [flightID]);
  return route;
}

function RoutePanel({route}: {route: RouteView}) {
  return (
    <div className="panel">
      <div className="panel__label">
        Route · {route.origin || "?"} → {route.destination || "?"}
      </div>
      <dl className="facts facts--route">
        {route.filed?.route && (
          <div className="facts__wide">
            <dt><i className="ink ink--filed" />filed</dt>
            <dd>
              <FiledRoute filed={route.filed} />
              {route.filed.cruise_ft ? ` · ${levelFt(route.filed.cruise_ft)}` : ""}
            </dd>
          </div>
        )}
        {nextPoint(route) && (
          <div className="facts__wide">
            <dt>next</dt>
            <dd className="route-next">{nextPoint(route)}</dd>
          </div>
        )}
        {route.vector ? (
          <div className="facts__wide">
            <dt><i className="ink ink--vector" />vector</dt>
            <dd>{vectorLabel(route.vector)} · {clock(route.vector.at)}Z</dd>
          </div>
        ) : (
          <div className="facts__wide">
            <dt><i className="ink ink--sid" />departure</dt>
            <dd>{route.departure ? procedureLabel(route.departure) : "no SID on the strip"}</dd>
          </div>
        )}
        <div className="facts__wide">
          <dt><i className="ink ink--arrival" />arrival</dt>
          <dd>{route.arrival ? procedureLabel(route.arrival) : "none"}</dd>
        </div>
        <div className="facts__wide">
          <dt><i className="ink ink--approach" />approach</dt>
          <dd>{route.approach ? procedureLabel(route.approach) : "none yet"}</dd>
        </div>
      </dl>
      {(route.plans ?? []).map((plan) => (
        <div key={`${plan.role}${plan.station}`} className="plan-list">
          <div className="panel__label">
            <i className={`ink ink--plan-${plan.role}`} />
            {plan.station || plan.role} plans · {clock(plan.at)}Z
          </div>
          <ul>
            {(plan.marks ?? []).map((m) => (
              <li key={`${m.kind}${m.label}`}>
                {m.label || m.kind}
                {m.due_in_nm === undefined || m.due_in_nm === null
                  ? ""
                  : m.due_in_nm > 0
                    ? ` · in ${m.due_in_nm.toFixed(1)} nm`
                    : " · due now"}
              </li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  );
}

// nextPoint is the filed point the aircraft is flying toward.
function nextPoint(route: RouteView): string {
  const points = route.filed?.points ?? [];
  const next = route.filed?.next ?? -1;
  return next >= 0 && next < points.length ? points[next].ident ?? "" : "";
}

// FiledRoute is the route string with what the aircraft has already flown
// dimmed and the point it is flying toward marked. The navlog names points
// the string does not, so a next point on an airway marks the airway.
function FiledRoute({filed}: {filed: NonNullable<RouteView["filed"]>}) {
  const tokens = (filed.route ?? "").split(/\s+/).filter(Boolean);
  const points = filed.points ?? [];
  const next = filed.next ?? -1;
  if (next < 0 || next >= points.length) {
    return <>{filed.route}</>;
  }
  const flown = new Set(points.slice(0, next).map((p) => p.ident));
  const toward = points[next].ident;
  let current = tokens.findIndex((t) => t === toward);
  if (current < 0) {
    let passed = -1;
    tokens.forEach((t, i) => {
      if (flown.has(t)) {
        passed = i;
      }
    });
    current = passed + 1;
  }
  return (
    <span className="route-tokens">
      {tokens.map((t, i) => (
        <span key={`${i}${t}`} className={i < current ? "route-tokens__flown" : i === current ? "route-tokens__now" : undefined}>
          {t}{" "}
        </span>
      ))}
    </span>
  );
}

// recalled and keep hold a viewer's own preferences in this browser. A
// private window or blocked storage simply forgets them.
function recalled<T>(key: string, fallback: T): T {
  try {
    const raw = window.localStorage.getItem(key);
    return raw === null ? fallback : (JSON.parse(raw) as T);
  } catch {
    return fallback;
  }
}

function keep(key: string, value: unknown) {
  try {
    window.localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // Not kept; the page still works for this visit.
  }
}
