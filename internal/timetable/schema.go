package timetable

// SchemaVersion is the timetable layout this package reads. The exporter in
// the research repository writes the same number and the same Schema text;
// a file with any other version is refused.
// Version 2 added takeoff_at, the moment the flight actually took off, and
// keyed the time indexes on the source day it is chosen by.
const SchemaVersion = 2

// CellDeg is the size of an area cell, the same two degrees surveillance
// partitions the picture by.
const CellDeg = 2

// Schema is the exporter's DDL, kept here so the tests can build a timetable
// and so a change to the layout shows up as a diff in both repositories.
const Schema = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE flights (
  id INTEGER PRIMARY KEY,
  callsign TEXT NOT NULL,
  operator TEXT,
  icao_type TEXT,
  registration TEXT,
  hex TEXT NOT NULL,
  origin TEXT NOT NULL,
  destination TEXT NOT NULL,
  takeoff_at INTEGER NOT NULL,
  takeoff_s INTEGER NOT NULL,
  duration_s INTEGER NOT NULL,
  source_day TEXT NOT NULL,
  cruise_ft INTEGER,
  departure_runway TEXT,
  arrival_runway TEXT,
  sid TEXT,
  star TEXT,
  route TEXT
);
CREATE INDEX flights_takeoff ON flights (source_day, takeoff_s);
CREATE INDEX flights_origin ON flights (origin, source_day, takeoff_s);
CREATE INDEX flights_destination ON flights (destination, source_day, takeoff_s);
CREATE TABLE tracks (flight_id INTEGER PRIMARY KEY REFERENCES flights(id), points_zjson BLOB NOT NULL);
CREATE TABLE flight_cells (cell TEXT NOT NULL, flight_id INTEGER NOT NULL, PRIMARY KEY (cell, flight_id));
CREATE TABLE profiles (
  icao_type TEXT NOT NULL, phase TEXT NOT NULL, band_ft INTEGER NOT NULL,
  gs_kts INTEGER NOT NULL, vs_fpm INTEGER NOT NULL, samples INTEGER NOT NULL,
  PRIMARY KEY (icao_type, phase, band_ft)
);
`
