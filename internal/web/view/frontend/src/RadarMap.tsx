import type {FeatureCollection} from "geojson";
import L from "leaflet";
import {useEffect, useRef} from "react";
import {feature} from "topojson-client";
import type {GeometryCollection, Topology} from "topojson-specification";
import countries50m from "world-atlas/countries-50m.json";



import {drawRoute} from "./RouteLayer";
import {inkOf} from "./types";
import type {PositionView, Role, RouteView, TrafficView} from "./types";

// The world as the console sees it: every controller on line where it works,
// every aircraft on the radar, the flights this viewer pinned in their own ink
// and the one being read with its route.

interface Props {
  positions: PositionView[];
  aircraft: TrafficView[];
  // pinned are the aircraft this viewer keeps an eye on.
  pinned: Set<string>;
  selectedPlane?: string;
  // focus moves the map to the selected plane each time it changes: picked
  // from search or a pinned card rather than on the map itself.
  focus: number;
  onSelectPlane: (id: string) => void;
  // route is the selected plane's route, drawn under the traffic.
  route?: RouteView | null;
}

const ROLE_LETTER: Record<Role, string> = {
  delivery: "D",
  ground: "G",
  tower: "T",
  departure: "DEP",
  approach: "A",
  center: "CTR",
  oceanic: "OCA",
};

// No street map: a radar shows land, water and borders and nothing else, so the
// traffic and the airspace are what stand out. Natural Earth's countries
// (public domain), drawn as shapes, with no tile server behind them.
const COUNTRIES = unwrapped(feature(
  countries50m as unknown as Topology,
  (countries50m as unknown as Topology).objects.countries as GeometryCollection,
) as unknown as FeatureCollection);

// Roads from a region's zoom in: zoomed out they are only noise.
const ROADS_FROM_ZOOM = 6;
// A canvas takes a colour, not a class, so the road ink is read from the
// stylesheet's own token.
const ROAD_COLOR =
  getComputedStyle(document.documentElement).getPropertyValue("--road").trim() || "#5e5a55";

// A ring that crosses the antimeridian is written with its longitudes jumping
// from +180 to -180, and drawn as written it is a band across the whole
// world: Russia, Fiji and Antarctica striped the map. Unwrapped, each point
// continues from the last, past 180 if need be, which is what a map that
// copies the world sideways draws correctly.
function unwrapped(collection: FeatureCollection): FeatureCollection {
  const ring = (points: number[][]) => {
    let shift = 0;
    return points.map((point, i) => {
      if (i > 0) {
        const step = point[0] + shift - (points[i - 1][0] + shiftAt[i - 1]);
        if (step > 180) shift -= 360;
        else if (step < -180) shift += 360;
      }
      shiftAt[i] = shift;
      return [point[0] + shift, point[1]];
    });
  };
  let shiftAt: number[] = [];
  const rings = (polygon: number[][][]) =>
    polygon.map((r) => {
      shiftAt = [];
      return ring(r);
    });
  // Antarctica's ring runs round the pole itself and cannot be unwrapped; no
  // controller works it, so it is left off.
  collection.features = collection.features.filter((f) => String(f.id) !== "010");
  for (const f of collection.features) {
    const g = f.geometry as {type: string; coordinates: unknown};
    if (g.type === "Polygon") {
      g.coordinates = rings(g.coordinates as number[][][]);
    } else if (g.type === "MultiPolygon") {
      g.coordinates = (g.coordinates as number[][][][]).map(rings);
    }
  }
  return collection;
}

export function RadarMap({positions, aircraft, pinned, selectedPlane, focus, onSelectPlane, route}: Props) {
  const host = useRef<HTMLDivElement>(null);
  const map = useRef<L.Map | null>(null);
  const layer = useRef<L.LayerGroup | null>(null);
  const routeLayer = useRef<L.LayerGroup | null>(null);
  const framed = useRef(false);
  const selectPlane = useRef(onSelectPlane);
  selectPlane.current = onSelectPlane;
  const belowFields = useRef<L.LayerGroup | null>(null);
  const lastChart = useRef<Chart | null>(null);
  // Airports with a controller on line: the ones whose names are shown.
  const staffed = useRef<Set<string>>(new Set());
  const facilities = positions.map((p) => (p.facility ?? "").toUpperCase()).sort().join(",");
  useEffect(() => {
    staffed.current = new Set(facilities.split(",").filter(Boolean));
    if (belowFields.current && lastChart.current) {
      drawAirports(belowFields.current, lastChart.current, staffed.current);
    }
  }, [facilities]);

  useEffect(() => {
    if (!host.current || map.current) {
      return;
    }
    // Before there is traffic to frame, the map opens over the middle of North
    // America: Rugby, North Dakota, the continent's geographic centre.
    const created = L.map(host.current, {zoomControl: true, worldCopyJump: true, attributionControl: true})
      .setView([48.37, -100.0], 3);
    // A view can be linked: #zoom/latitude/longitude opens the map there and
    // keeps it there rather than framing the traffic.
    const linked = /^#(\d{1,2})\/(-?\d+(?:\.\d+)?)\/(-?\d+(?:\.\d+)?)$/.exec(window.location.hash);
    if (linked) {
      created.setView([Number(linked[2]), Number(linked[3])], Number(linked[1]));
      framed.current = true;
    }
    // Land in a pane of its own, beneath everything drawn on it.
    created.createPane("land").style.zIndex = "250";
    L.geoJSON(COUNTRIES, {
      pane: "land",
      interactive: false,
      style: () => ({className: "land"}),
    }).addTo(created);
    // Major highways, the way a network radar shows them: faint lines over
    // the land from a region's zoom in, fetched once when first needed and
    // drawn on a canvas because there are nine thousand of them.
    const roads = L.layerGroup();
    let roadsAsked = false;
    const showRoads = () => {
      const wanted = created.getZoom() >= ROADS_FROM_ZOOM;
      if (wanted && !roadsAsked) {
        roadsAsked = true;
        fetch("/dashboard/assets/roads.json", {credentials: "same-origin"})
          .then((response) => (response.ok ? (response.json() as Promise<FeatureCollection>) : null))
          .then((collection) => {
            if (collection) {
              // Leaflet passes renderer through to every path; its types
              // only list it on the path options.
              const options: L.GeoJSONOptions & L.PathOptions = {
                pane: "land",
                interactive: false,
                renderer: L.canvas({pane: "land"}),
                style: () => ({color: ROAD_COLOR, weight: 1.2, opacity: 0.8}),
              };
              L.geoJSON(collection, options).addTo(roads);
            }
          })
          .catch(() => undefined);
      }
      if (wanted && !created.hasLayer(roads)) {
        roads.addTo(created);
      } else if (!wanted && created.hasLayer(roads)) {
        created.removeLayer(roads);
      }
    };
    created.on("zoomend", showRoads);
    showRoads();
    created.attributionControl.addAttribution("Borders and roads: Natural Earth");
    // Airports, under the airspace and the traffic.
    created.createPane("chart").style.zIndex = "360";
    created.getPane("chart")!.style.pointerEvents = "none";
    const fields = L.layerGroup().addTo(created);
    belowFields.current = fields;
    let asked = 0;
    const redraw = () => {
      const bounds = created.getBounds();
      const zoom = created.getZoom();
      const ticket = ++asked;
      const query = new URLSearchParams({
        s: bounds.getSouth().toFixed(3), w: bounds.getWest().toFixed(3),
        n: bounds.getNorth().toFixed(3), e: bounds.getEast().toFixed(3), z: String(zoom),
      });
      fetch(`/v1/dashboard/chart?${query}`, {credentials: "same-origin", cache: "no-store"})
        .then((response) => (response.ok ? (response.json() as Promise<Chart>) : null))
        .then((chart) => {
          if (chart && ticket === asked) {
            lastChart.current = chart;
            drawAirports(fields, chart, staffed.current);
          }
        })
        .catch(() => undefined);
    };
    created.on("moveend", redraw);
    redraw();
    // The selected plane's route: its lines in the overlay pane with the
    // airspace, under the traffic's markers.
    routeLayer.current = L.layerGroup().addTo(created);
    layer.current = L.layerGroup().addTo(created);
    map.current = created;
    return () => {
      created.remove();
      map.current = null;
    };
  }, []);

  // The route is redrawn whenever the stream sends a new one: a new vector, a
  // runway changed with the wind, or the aircraft moving on.
  useEffect(() => {
    const group = routeLayer.current;
    if (!group) {
      return;
    }
    const plane = aircraft.find((a) => a.flight_id === route?.flight_id || a.id === selectedPlane);
    drawRoute(group, route ?? null, plane?.lon);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route]);

  // Fly to a plane picked off the map, keeping the zoom unless it is far out.
  useEffect(() => {
    const m = map.current;
    const plane = aircraft.find((a) => a.id === selectedPlane);
    if (!m || !focus || !plane) {
      return;
    }
    m.flyTo([plane.lat, plane.lon], Math.max(m.getZoom(), 8), {duration: 0.6});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focus]);

  useEffect(() => {
    const m = map.current;
    const group = layer.current;
    if (!m || !group) {
      return;
    }
    group.clearLayers();

    // The airspace each controller on line owns, an expected one dashed.
    for (const p of positions) {
      for (const ring of p.area ?? []) {
        L.polygon(unwrapRing(ring, p.lon), {
          className: `area area--${p.role}${p.expecting || p.listening ? " area--expecting" : ""}`,
          interactive: false,
        }).addTo(group);
      }
    }

    // Controllers, one label per place: an airport with Delivery, Ground and
    // Tower on line is one label with three chips, the way a radar shows it.
    const places = new Map<string, PositionView[]>();
    for (const p of positions) {
      if (!p.lat && !p.lon) {
        continue;
      }
      const place = `${p.facility}|${(p.lat ?? 0).toFixed(3)}|${(p.lon ?? 0).toFixed(3)}`;
      places.set(place, [...(places.get(place) ?? []), p]);
    }
    for (const [, here] of places) {
      const first = here[0];
      const chips = here
        .map((p) => {
          const expecting = p.expecting ? " chip--expecting" : p.listening ? " chip--listening" : "";
          const title = `${p.id} ${mhz(p.frequency_hz)}${p.expecting ? " (expecting)" : p.listening ? " (listening)" : ""}`;
          return `<span class="chip chip--${p.role}${expecting}" title="${title}">${ROLE_LETTER[p.role]}</span>`;
        })
        .join("");
      L.marker([first.lat ?? 0, first.lon ?? 0], {
        icon: L.divIcon({
          className: "atc-label",
          html: `<div class="atc-label__box"><span class="atc-label__icao">${first.facility ?? first.id}</span>${chips}</div>`,
          iconSize: undefined,
          iconAnchor: [0, 12],
        }),
        zIndexOffset: 1000,
        interactive: false,
      }).addTo(group);
    }

    // Aircraft.
    for (const a of aircraft) {
      const ours = pinned.has(a.id);
      const kind = ours ? "ours" : inkOf(a);
      const picked = a.id === selectedPlane;
      const label = a.callsign || a.id.slice(0, 7);
      const level = a.on_ground ? "GND" : String(Math.round(a.alt_ft / 100)).padStart(3, "0");
      // The route on the third line, as a data block carries it: the point
      // it is flying toward, then where it is going.
      const toward = a.next && a.next !== a.destination ? `${a.next}›` : "";
      const going = a.destination ? `<br/><span class="plane__route">${toward}${a.destination}</span>` : "";
      L.marker([a.lat, a.lon], {
        icon: L.divIcon({
          className: `plane plane--${kind}${picked ? " plane--picked" : ""}`,
          html:
            `<svg viewBox="-12 -12 24 24" width="22" height="22" style="transform: rotate(${Math.round(a.trk)}deg)">` +
            `<path d="M0 -10 L2 -3 L9 1 L9 3 L2 1 L1.5 7 L4 9 L4 10 L0 9 L-4 10 L-4 9 L-1.5 7 L-2 1 L-9 3 L-9 1 L-2 -3 Z"/></svg>` +
            `<span class="plane__tag">${label}<br/>${level} ${Math.round(a.gs_kts)}${going}</span>`,
          iconSize: [22, 22],
          iconAnchor: [11, 11],
        }),
        // Above the controller labels (1000): a pilot at a staffed field sits
        // under its label, and could not be clicked through it.
        zIndexOffset: picked ? 3000 : ours ? 2600 : a.participant ? 2400 : a.simulated ? 2200 : 2000,
      })
        .on("click", () => selectPlane.current(a.id))
        .addTo(group);
    }

    // The first time there is something to show, frame it.
    if (!framed.current) {
      const points: L.LatLngExpression[] = [
        ...positions.filter((p) => p.lat || p.lon).map((p) => [p.lat ?? 0, p.lon ?? 0] as L.LatLngTuple),
        ...aircraft.filter((a) => a.participant).map((a) => [a.lat, a.lon] as L.LatLngTuple),
      ];
      if (points.length > 0) {
        m.fitBounds(L.latLngBounds(points).pad(0.4), {maxZoom: 9});
        framed.current = true;
      }
    }
  }, [positions, aircraft, pinned, selectedPlane]);

  return <div className="radar" ref={host} />;
}

function mhz(hz?: number): string {
  return hz ? (hz / 1e6).toFixed(3) : "—";
}

interface Chart {
  airports: {icao: string; name?: string; lat: number; lon: number; major?: boolean}[] | null;
}

// Airports only: a ring and the identifier, and the name only where a
// controller is on line, so the field being worked is the one that reads.
function drawAirports(group: L.LayerGroup, chart: Chart, staffed: Set<string>) {
  group.clearLayers();
  for (const a of chart.airports ?? []) {
    const worked = staffed.has(a.icao.toUpperCase());
    const named = worked && a.name ? `<em>${escape(a.name)}</em>` : "";
    L.marker([a.lat, a.lon], {
      pane: "chart",
      interactive: false,
      icon: L.divIcon({
        className: `airport${a.major ? " airport--major" : ""}${worked ? " airport--worked" : ""}`,
        html: `<svg viewBox="-6 -6 12 12" width="12" height="12"><circle r="4"/></svg><span>${escape(a.icao)}${named}</span>`,
        iconSize: [12, 12],
        iconAnchor: [6, 6],
      }),
    }).addTo(group);
  }
}

function escape(text: string): string {
  return text.replace(/[&<>"]/g, (c) => ({"&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;"})[c] ?? c);
}

// unwrapRing draws an airspace outline that crosses the 180th meridian as one
// shape. Its points are published at their own longitudes, so an edge from
// 179°E to 179°W runs the long way round the world and Auckland Oceanic, the
// Melbourne and Brisbane centres came out as bands across the whole map. Each
// point is moved to within half a world of the one before it, and the ring is
// shifted by whole turns to sit by the position it belongs to.
function unwrapRing(ring: [number, number][], nearLon?: number): L.LatLngTuple[] {
  const out: L.LatLngTuple[] = [];
  let previous: number | undefined;
  for (const [lat, lon] of ring) {
    let at = lon;
    if (previous !== undefined) {
      while (at - previous > 180) at -= 360;
      while (at - previous < -180) at += 360;
    }
    out.push([lat, at]);
    previous = at;
  }
  if (out.length > 0 && nearLon !== undefined && nearLon !== 0) {
    const mean = out.reduce((sum, [, lon]) => sum + lon, 0) / out.length;
    const turns = Math.round((nearLon - mean) / 360);
    if (turns !== 0) {
      for (const point of out) point[1] += turns * 360;
    }
  }
  return out;
}
