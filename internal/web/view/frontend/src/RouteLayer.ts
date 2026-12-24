import L from "leaflet";

import type {InstructionView, ProcedureView, RoutePoint, RouteView} from "./types";

// One flight's route over the radar: what it filed, what it flew, what it was
// told to fly on the way out and on the way in, and where each instruction
// was said. Each in its own ink, so a vector that points away from the
// procedure, or a descent given late on the track, is visible at a glance.

const line = (points: RoutePoint[] | null | undefined): L.LatLngTuple[] =>
  (points ?? []).map((p) => [p.lat, p.lon] as L.LatLngTuple);

export function drawRoute(group: L.LayerGroup, route: RouteView | null, nearLon?: number) {
  group.clearLayers();
  if (!route) {
    return;
  }
  const shift = (points: L.LatLngTuple[]) => unwrapped(points, nearLon);

  // Filed, underneath everything: the line the plan expected.
  const filed = line(route.filed?.points);
  if (filed.length > 1) {
    L.polyline(shift(filed), {className: "route route--filed", interactive: false}).addTo(group);
    fixes(group, route.filed?.points ?? [], "route-fix route-fix--filed", nearLon);
  }

  // Flown: where it has actually been.
  const flown = (route.flown ?? []).map((p) => [p.lat, p.lon] as L.LatLngTuple);
  if (flown.length > 1) {
    L.polyline(shift(flown), {className: "route route--flown", interactive: false}).addTo(group);
  }

  // The departure: the vector it has now, otherwise the procedure.
  if (route.vector?.line && route.vector.line.length > 1) {
    const v = route.vector;
    L.polyline(shift(v.line!.map(([lat, lon]) => [lat, lon] as L.LatLngTuple)), {
      className: `route route--vector${v.direct ? " route--direct" : ""}`,
    })
      .bindTooltip(vectorLabel(v), {sticky: true})
      .addTo(group);
    if (v.toward_point) {
      fixes(group, [v.toward_point], "route-fix route-fix--vector", nearLon);
    }
  } else if (route.departure) {
    procedure(group, route.departure, "sid", nearLon);
  }

  // The way in: the arrival and the approach in inks of their own.
  if (route.arrival) {
    procedure(group, route.arrival, "arrival", nearLon);
  }
  if (route.approach) {
    procedure(group, route.approach, "approach", nearLon);
  }

  // What each position working the flight intends next: the top of descent,
  // the downwind it will turn base from, where a vector ends. Dashed in the
  // position's own colour, so the plan reads against what was actually said.
  for (const plan of route.plans ?? []) {
    for (const l of plan.lines ?? []) {
      L.polyline(shift(l.points.map(([lat, lon]) => [lat, lon] as L.LatLngTuple)), {
        className: `plan plan--${plan.role} plan--${l.kind}`,
      })
        .bindTooltip(`${escape(plan.station || plan.role)} plans: ${escape(l.label || l.kind)}`, {sticky: true})
        .addTo(group);
    }
    for (const mark of plan.marks ?? []) {
      const due =
        mark.due_in_nm === undefined || mark.due_in_nm === null
          ? ""
          : mark.due_in_nm > 0
            ? ` · in ${mark.due_in_nm.toFixed(1)} nm`
            : " · due now";
      const short = MARK_SHORT[mark.kind] || mark.label || mark.kind.replace(/_/g, " ").toUpperCase();
      L.marker(shift([[mark.lat, mark.lon]])[0], {
        icon: L.divIcon({
          className: `plan-mark plan-mark--${plan.role} plan-mark--${mark.kind}`,
          html: `<svg viewBox="-6 -6 12 12" width="12" height="12"><path d="M0 -5 L5 0 L0 5 L-5 0 Z"/></svg><span>${escape(short)}${due}</span>`,
          iconSize: [12, 12],
          iconAnchor: [6, 6],
        }),
        zIndexOffset: 800,
      })
        .bindTooltip(
          `<b>${escape(plan.station || plan.role)}</b> plans ${escape(mark.label || mark.kind)}` +
            `${mark.alt_ft ? ` · ${Math.round(mark.alt_ft / 100).toString().padStart(3, "0")}` : ""}${due}`,
          {className: "said-tip"},
        )
        .addTo(group);
    }
  }

  // What was said, where it was said.
  for (const said of route.instructions ?? []) {
    if (!said.lat && !said.lon) {
      continue;
    }
    L.circleMarker(shift([[said.lat ?? 0, said.lon ?? 0]])[0], {
      radius: 4,
      className: `said said--${kindOf(said)} said--${said.role}`,
    })
      .bindTooltip(
        `<b>${escape(said.station || said.role)}</b> ${time(said.at)}Z · ${Math.round((said.alt_ft ?? 0) / 100)
          .toString()
          .padStart(3, "0")}<br/>${escape(said.text)}`,
        {sticky: true, className: "said-tip"},
      )
      .addTo(group);
  }
}

const MARK_SHORT: Record<string, string> = {
  top_of_descent: "TOD",
  crossing: "X",
  level_by: "LVL",
  restriction: "",
  turn_base: "BASE",
  join: "JOIN",
  end_vector: "DCT",
  rejoin: "",
};

function procedure(group: L.LayerGroup, p: ProcedureView, ink: string, nearLon?: number) {
  const points = line(p.points);
  if (points.length < 2) {
    return;
  }
  L.polyline(unwrapped(points, nearLon), {
    className: `route route--${ink}${p.cleared ? " route--cleared" : ""}`,
  })
    .bindTooltip(procedureLabel(p), {sticky: true})
    .addTo(group);
  fixes(group, p.points ?? [], `route-fix route-fix--${ink}`, nearLon);
}

function fixes(group: L.LayerGroup, points: RoutePoint[], className: string, nearLon?: number) {
  for (const p of points) {
    if (!p.ident) {
      continue;
    }
    const restriction = p.alt_ft ? ` ${ruleOf(p.alt_rule)}${Math.round(p.alt_ft / 100).toString().padStart(3, "0")}` : "";
    L.marker(unwrapped([[p.lat, p.lon]], nearLon)[0], {
      interactive: false,
      icon: L.divIcon({
        className,
        html: `<svg viewBox="-5 -5 10 10" width="8" height="8"><path d="M0 -4 L4 4 L-4 4 Z"/></svg><span>${escape(p.ident)}${restriction}${p.vectored ? " ▸VECT" : ""}</span>`,
        iconSize: [8, 8],
        iconAnchor: [4, 4],
      }),
    }).addTo(group);
  }
}

export function vectorLabel(v: NonNullable<RouteView["vector"]>): string {
  if (v.direct) {
    return `${v.role}: direct ${v.toward ?? ""}`;
  }
  const heading = String(v.heading_deg ?? 0).padStart(3, "0");
  return `${v.role}: heading ${heading}°${v.toward ? ` for ${v.toward}` : ""}`;
}

export function procedureLabel(p: ProcedureView): string {
  const runway = p.runway ? ` RWY ${p.runway}` : "";
  const transition = p.transition ? `.${p.transition}` : "";
  const ident = p.ident || (p.source.includes("visual") ? "visual" : p.kind);
  return `${ident}${transition}${runway} (${p.source}${p.cleared ? ", cleared" : ""})`;
}

function kindOf(said: InstructionView): string {
  const text = said.text.toLowerCase();
  if (/\bdescen|\bdescend/.test(text)) return "descend";
  if (/\bclimb/.test(text)) return "climb";
  if (/\bheading\b|\bturn (left|right)\b|\bdirect\b/.test(text)) return "turn";
  if (/\bcleared\b/.test(text)) return "clearance";
  return "other";
}

function ruleOf(rule?: string): string {
  switch (rule) {
    case "+":
      return "↑";
    case "-":
      return "↓";
    case "B":
      return "↕";
    default:
      return "@";
  }
}

// unwrapped keeps a line that crosses the 180th meridian in one piece, and
// near the aircraft it belongs to.
function unwrapped(points: L.LatLngTuple[], nearLon?: number): L.LatLngTuple[] {
  const out: L.LatLngTuple[] = [];
  let previous: number | undefined;
  for (const [lat, lon] of points) {
    let at = lon;
    if (previous !== undefined) {
      while (at - previous > 180) at -= 360;
      while (at - previous < -180) at += 360;
    } else if (nearLon !== undefined) {
      while (at - nearLon > 180) at -= 360;
      while (at - nearLon < -180) at += 360;
    }
    out.push([lat, at]);
    previous = at;
  }
  return out;
}

function time(at: string): string {
  return new Date(at).toISOString().slice(11, 19);
}

function escape(text: string): string {
  return text.replace(/[&<>"]/g, (c) => ({"&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;"})[c] ?? c);
}
