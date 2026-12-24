// The positions view as /v1/dashboard/positions serves it.

export type Role =
  | "delivery"
  | "ground"
  | "tower"
  | "departure"
  | "approach"
  | "center"
  | "oceanic";

export interface FlightView {
  id: string;
  callsign?: string;
  type?: string;
  connected: boolean;
  frequency_hz?: number;
  lat: number;
  lon: number;
  alt_ft: number;
  gs_kts: number;
  hdg: number;
  on_ground: boolean;
  airport?: string;
  squawk?: string;
}

export interface TrafficView {
  id: string;
  flight_id?: string;
  callsign?: string;
  type?: string;
  class: string;
  participant: boolean;
  // simulated is an aircraft this console flies itself, never a real pilot.
  simulated?: boolean;
  connected: boolean;
  lat: number;
  lon: number;
  alt_ft: number;
  gs_kts: number;
  trk: number;
  on_ground: boolean;
  distance_nm?: number;
  squawk?: string;
  origin?: string;
  destination?: string;
  next?: string;
}

export interface LineView {
  at: string;
  kind: "pilot" | "atc";
  text: string;
  callsign?: string;
  heard: boolean;
}

export interface PositionView {
  id: string;
  role: Role;
  facility?: string;
  frequency_hz?: number;
  last_active: string;
  connected: boolean;
  lat?: number;
  lon?: number;
  area?: [number, number][][];
  volumes?: AreaVolume[];
  expecting?: boolean;
  listening?: boolean;
  flights: FlightView[] | null;
  traffic: TrafficView[] | null;
  conversation: LineView[] | null;
}

export interface PositionsView {
  generated_at: string;
  positions: PositionView[] | null;
  aircraft: TrafficView[] | null;
}

// One published volume of a position's airspace, with its vertical limits.
export interface AreaVolume {
  floor_ft: number;
  ceiling_ft: number;
  points: [number, number][];
}

// One flight's route as /v1/dashboard/flights/{id}/route serves it.
export interface RoutePoint {
  ident?: string;
  lat: number;
  lon: number;
  alt_ft?: number;
  alt_rule?: string;
  speed_kts?: number;
  vectored?: boolean;
}

export interface TrailPoint {
  at: string;
  lat: number;
  lon: number;
  alt_ft: number;
  gs_kts: number;
  on_ground?: boolean;
}

export interface ProcedureView {
  kind: string;
  ident?: string;
  transition?: string;
  runway?: string;
  source: string;
  cleared?: boolean;
  points?: RoutePoint[] | null;
}

export interface VectorView {
  role: string;
  heading_deg?: number;
  true_deg?: number;
  direct?: boolean;
  toward?: string;
  toward_point?: RoutePoint;
  text?: string;
  at: string;
  line?: [number, number][] | null;
}

export interface InstructionView {
  at: string;
  role: string;
  station?: string;
  text: string;
  category?: string;
  lat?: number;
  lon?: number;
  alt_ft?: number;
}

export interface RouteView {
  flight_id: string;
  callsign?: string;
  telephony?: string;
  origin?: string;
  destination?: string;
  filed?: {route?: string; cruise_ft?: number; aircraft_type?: string; points: RoutePoint[] | null; next?: number};
  flown?: TrailPoint[] | null;
  departure?: ProcedureView;
  vector?: VectorView;
  arrival?: ProcedureView;
  approach?: ProcedureView;
  instructions?: InstructionView[] | null;
  plans?: PlanView[] | null;
  conversation?: FlightLineView[] | null;
}

// One line of a flight's conversation, across every position it talked to.
export interface FlightLineView {
  at: string;
  kind: "pilot" | "atc";
  text: string;
  role?: Role;
  station?: string;
  frequency_hz?: number;
  overheard?: boolean;
  other?: string;
  delivered?: boolean;
}

// What a position intends for the flight next, in its own geometry.
export interface PlanView {
  role: string;
  station?: string;
  at: string;
  marks?: {kind: string; label?: string; lat: number; lon: number; alt_ft?: number; due_in_nm?: number}[] | null;
  lines?: {kind: string; label?: string; points: [number, number][]}[] | null;
}

// inkOf is which ink a track is drawn in: a real pilot, an aircraft the
// console flies, or anything else.
export function inkOf(t: {participant: boolean; simulated?: boolean}): "pax" | "ai" | "other" {
  return t.participant ? "pax" : t.simulated ? "ai" : "other";
}
