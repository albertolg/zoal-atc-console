package navdata_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

const legColumns = `(approach_leg_id INTEGER PRIMARY KEY, approach_id INTEGER, is_missed INTEGER, type TEXT, fix_ident TEXT, course REAL, is_true_course INTEGER, alt_descriptor TEXT, altitude1 REAL, arinc_descr_code TEXT, speed_limit_type TEXT, speed_limit INTEGER, vertical_angle REAL, recommended_fix_ident TEXT, recommended_fix_region TEXT, recommended_fix_laty REAL, recommended_fix_lonx REAL, distance REAL, theta REAL)`

func procedureExport(t *testing.T, statements ...string) string {
	return navigraphExport(t, append([]string{
		`CREATE TABLE approach (approach_id INTEGER PRIMARY KEY, airport_ident TEXT, arinc_name TEXT, runway_name TEXT, type TEXT, suffix TEXT, fix_ident TEXT)`,
		`CREATE TABLE approach_leg ` + legColumns,
		`CREATE TABLE transition (transition_id INTEGER PRIMARY KEY, approach_id INTEGER, type TEXT, fix_ident TEXT)`,
		`CREATE TABLE transition_leg (transition_leg_id INTEGER PRIMARY KEY, transition_id INTEGER, type TEXT, fix_ident TEXT, course REAL, is_true_course INTEGER, alt_descriptor TEXT, altitude1 REAL, arinc_descr_code TEXT, speed_limit_type TEXT, speed_limit INTEGER, vertical_angle REAL, recommended_fix_ident TEXT, recommended_fix_region TEXT, recommended_fix_laty REAL, recommended_fix_lonx REAL, distance REAL, theta REAL)`,
	}, statements...)...)
}

// DEDKI5 as the export writes it: each runway row carries the common route
// folded in, and every row repeats the enroute transitions.
func dedkiExport(t *testing.T) string {
	return procedureExport(t,
		`INSERT INTO approach VALUES (1, 'CYYZ', 'RW33L', '33L', 'GPS', 'D', 'DEDKI5'), (2, 'CYYZ', 'RW05', '05', 'GPS', 'D', 'DEDKI5'), (3, 'CYYZ', 'I05', '05', 'ILS', '', 'KERPU')`,
		`INSERT INTO approach_leg (approach_id, is_missed, type, fix_ident, course, is_true_course, alt_descriptor, altitude1) VALUES
			(1, 0, 'VA', NULL, 327, 0, '+', 1100), (1, 0, 'VM', NULL, 345, 0, 'A', 0), (1, 0, 'DF', 'VIVET', 0, 0, 'A', 0),
			(1, 0, 'TF', 'DUVAK', 0, 0, 'A', 0), (1, 0, 'TF', 'PUTON', 0, 0, 'A', 0), (1, 0, 'TF', 'DEDKI', 0, 0, 'A', 0),
			(2, 0, 'VA', NULL, 57, 0, '+', 1100), (2, 0, 'VM', NULL, 90, 0, 'A', 0), (2, 0, 'DF', 'ZIBRA', 0, 0, 'A', 0),
			(2, 0, 'TF', 'VIVET', 0, 0, 'A', 0), (2, 0, 'TF', 'DUVAK', 0, 0, 'A', 0), (2, 0, 'TF', 'PUTON', 0, 0, 'A', 0), (2, 0, 'TF', 'DEDKI', 0, 0, 'A', 0),
			(3, 0, 'IF', 'DULPA', 0, 0, '+', 3000), (3, 0, 'CF', 'KERPU', 57, 0, '+', 3000), (3, 0, 'CF', 'RW05', 57, 0, 'A', 618),
			(3, 0, 'RF', 'XYZZY', 140, 0, 'A', 0), (3, 0, 'CF', 'TRUEC', 57, 1, 'A', 0)`,
		`UPDATE approach_leg SET arinc_descr_code = 'E  I' WHERE fix_ident = 'DULPA'`,
		`UPDATE approach_leg SET arinc_descr_code = 'E  F' WHERE fix_ident = 'KERPU'`,
		`UPDATE approach_leg SET arinc_descr_code = 'G  M' WHERE fix_ident = 'RW05'`,
		`UPDATE approach_leg SET vertical_angle = -3.8 WHERE fix_ident IN ('KERPU', 'RW05')`,
		`INSERT INTO approach_leg (approach_id, is_missed, type, fix_ident, course, is_true_course, alt_descriptor, altitude1, arinc_descr_code, speed_limit_type, speed_limit) VALUES
			(3, 1, 'VA', NULL, 57, 0, '+', 1100, '  M ', NULL, NULL), (3, 1, 'HM', 'AVTEK', 13, 0, '+', 3000, 'EE H', '-', 230)`,
		`INSERT INTO transition VALUES (10, 1, 'F', 'MIGLO'), (11, 2, 'F', 'MIGLO'), (12, 3, 'F', 'XIGAM')`,
		`INSERT INTO transition_leg (transition_id, type, fix_ident, course, is_true_course, alt_descriptor, altitude1) VALUES
			(10, 'IF', 'DEDKI', 0, 0, 'A', 0), (10, 'TF', 'SANIN', 0, 0, 'A', 0), (10, 'TF', 'MIGLO', 0, 0, 'A', 0),
			(11, 'IF', 'DEDKI', 0, 0, 'A', 0), (11, 'TF', 'SANIN', 0, 0, 'A', 0), (11, 'TF', 'MIGLO', 0, 0, 'A', 0),
			(12, 'IF', 'XIGAM', 0, 0, '+', 4000), (12, 'TF', 'DULPA', 0, 0, '+', 3000)`,
	)
}

func navigraphProcedure(t *testing.T, procedures []contract.Procedure, ident string) contract.Procedure {
	t.Helper()
	for _, procedure := range procedures {
		if procedure.Ident == ident {
			return procedure
		}
	}
	t.Fatalf("no %s", ident)
	return contract.Procedure{}
}

func fixes(legs []contract.ProcedureLeg) []string {
	var out []string
	for _, leg := range legs {
		out = append(out, leg.Path+":"+leg.Fix)
	}
	return out
}

func TestADepartureReadFromTheExportIsFlownAsCIFPPublishesIt(t *testing.T) {
	published, err := navdata.ReadNavigraphProcedures(context.Background(), dedkiExport(t))
	require.NoError(t, err)
	dedki := navigraphProcedure(t, published["CYYZ"], "DEDKI5")

	assert.Equal(t, contract.ProcedureSID, dedki.Kind)
	assert.Equal(t, []string{"05", "33L"}, dedki.Runways)
	assert.Equal(t, []string{"MIGLO"}, dedki.Transitions, "every runway row repeats the transition; the procedure has it once")
	assert.True(t, dedki.RadarVectored)
	assert.Equal(t, 1100, dedki.ClimbToFt)

	heading, rejoin, found := dedki.VectorSegment("33L", "MIGLO")
	require.True(t, found)
	assert.Equal(t, 345, heading)
	assert.Equal(t, "VIVET", rejoin, "off 33L the aircraft rejoins at VIVET, not at the transition")

	assert.Equal(t, []string{"VA:", "VM:", "DF:VIVET", "TF:DUVAK", "TF:PUTON", "TF:DEDKI", "TF:SANIN", "TF:MIGLO"},
		fixes(dedki.Path("33L", "MIGLO")))
	assert.Equal(t, []string{"VA:", "VM:", "DF:ZIBRA", "TF:VIVET", "TF:DUVAK", "TF:PUTON", "TF:DEDKI"},
		fixes(dedki.Path("05", "")))
	assert.Equal(t, []string{"DF:VIVET", "TF:DUVAK", "TF:PUTON", "TF:DEDKI"}, fixes(dedki.Path("", "")),
		"the route both runways share is the common route, asked for without a runway")
}

func TestAnApproachReadFromTheExportKnowsItsKindAndRunway(t *testing.T) {
	published, err := navdata.ReadNavigraphProcedures(context.Background(), dedkiExport(t))
	require.NoError(t, err)
	ils := navigraphProcedure(t, published["CYYZ"], "I05")

	assert.Equal(t, contract.ProcedureApproach, ils.Kind)
	assert.Equal(t, contract.ApproachILS, ils.Approach)
	assert.Equal(t, []string{"05"}, ils.Runways)
	assert.Equal(t, []string{"XIGAM"}, ils.Transitions)

	legs := ils.Path("05", "XIGAM")
	assert.Equal(t, []string{"IF:XIGAM", "TF:DULPA", "CF:KERPU", "CF:RW05", "RF:XYZZY", "CF:TRUEC"}, fixes(legs),
		"the path ends where the missed approach begins")
	assert.Equal(t, contract.FixFinalApproachCourse, legs[1].Role)
	assert.Equal(t, contract.FixFinalApproach, legs[2].Role)
	assert.Equal(t, contract.FixMissedApproachPoint, legs[3].Role)
	assert.Zero(t, legs[1].DescentDeg)
	assert.Equal(t, 3.8, legs[3].DescentDeg)

	missed := ils.MissedApproach()
	require.Len(t, missed, 2)
	assert.Equal(t, "HM:AVTEK", missed[1].Path+":"+missed[1].Fix)
	assert.Equal(t, contract.FixHolding, missed[1].Role)
	assert.Equal(t, 230, missed[1].SpeedKts)
	assert.Equal(t, "-", missed[1].SpeedRule)
	assert.Equal(t, 3000, legs[2].AltitudeFt)
	assert.Equal(t, "+", legs[2].AltitudeRule)
	assert.Equal(t, "@", legs[3].AltitudeRule, "the export's A is at")
	assert.Zero(t, legs[4].CourseDeg, "an arc publishes no one course")
	assert.Zero(t, legs[5].CourseDeg, "a true course is not said as magnetic")
	assert.Equal(t, 57, legs[5].TrueCourseDeg)
}

func navigraphExport(t *testing.T, statements ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "little_navmap_navigraph.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	for _, statement := range append([]string{}, statements...) {
		_, err := db.Exec(statement)
		require.NoError(t, err)
	}
	return path
}

func TestLocalizersAreReadPerRunwayEnd(t *testing.T) {
	path := navigraphExport(t,
		`CREATE TABLE ils (ils_id INTEGER PRIMARY KEY, ident TEXT, frequency INTEGER, gs_pitch REAL, loc_airport_ident TEXT, loc_runway_name TEXT, loc_heading REAL, laty REAL, lonx REAL)`,
		`INSERT INTO ils VALUES (1, 'ITX', 109700, 3.0, 'CYYZ', '05', 47.0, 43.66, -79.62), (2, 'IVWH', 111700, NULL, 'KDCA', '19', 136.0, 38.85, -77.03), (3, 'G', 20001, 3.0, 'KXXX', '09', 90, 0, 0)`,
	)
	localizers, err := navdata.ReadNavigraphLocalizers(context.Background(), path)
	require.NoError(t, err)
	require.Len(t, localizers["CYYZ"], 1)
	assert.Equal(t, contract.FrequencyHz(109_700_000), localizers["CYYZ"][0].FrequencyHz)
	assert.InDelta(t, 3.0, localizers["CYYZ"][0].GlideslopeDeg, 0.001)
	assert.Zero(t, localizers["KDCA"][0].GlideslopeDeg, "an LDA with no glideslope")
	assert.Zero(t, localizers["KXXX"][0].FrequencyHz, "a GLS channel is not a frequency")
}

// Los Angeles's GMN7 as the export writes it, off 06B to a distance of LAX and
// off 24B to a radial of SMO, and Newark's EWR5 to a distance of an ILS's DME,
// which the export gives no region.
func TestTheExportsLegsThatEndAtANavaid(t *testing.T) {
	path := procedureExport(t,
		`INSERT INTO approach VALUES (1, 'KLAX', 'RW06B', '06B', 'GPS', 'D', 'GMN7'), (2, 'KEWR', 'RW22L', '22L', 'GPS', 'D', 'EWR5')`,
		`INSERT INTO approach_leg (approach_id, is_missed, type, course, is_true_course, recommended_fix_ident, recommended_fix_region, recommended_fix_laty, recommended_fix_lonx, distance, theta) VALUES
			(1, 0, 'VD', 71, 0, 'LAX', 'K2', 33.93315, -118.43201389, 3, NULL),
			(1, 0, 'VR', 251, 0, 'SMO', 'K2', 34.01024444, -118.45671667, 0, 154),
			(1, 0, 'CF', 71, 0, 'LAX', 'K2', 33.93315, -118.43201389, 9, 80),
			(2, 0, 'VD', 190, 0, 'ILSQ', NULL, 40.69543056, -74.16156389, 2.2999999523162842, NULL),
			(2, 0, 'FC', 190, 0, 'ILSQ', NULL, 40.69543056, -74.16156389, 5.5, NULL),
			(2, 0, 'VD', 190, 0, NULL, NULL, NULL, NULL, 4, NULL)`)
	procedures, err := navdata.ReadNavigraphProcedures(context.Background(), path)
	require.NoError(t, err)
	legs := procedures["KLAX"][0].Segments[0].Legs
	assert.Equal(t, contract.LegEnd{Navaid: "LAX", Region: "K2", LatitudeDeg: 33.93315, LongitudeDeg: -118.43201389, DistanceNM: 3}, legs[0].End)
	assert.Equal(t, contract.LegEnd{Navaid: "SMO", Region: "K2", LatitudeDeg: 34.01024444, LongitudeDeg: -118.45671667, RadialDeg: 154}, legs[1].End)
	assert.Zero(t, legs[2].End, "a leg that ends at a fix")
	legs = procedures["KEWR"][0].Segments[0].Legs
	assert.Equal(t, contract.LegEnd{Navaid: "ILSQ", LatitudeDeg: 40.69543056, LongitudeDeg: -74.16156389, DistanceNM: 2.3}, legs[0].End)
	assert.Equal(t, contract.LegEnd{DistanceNM: 5.5}, legs[1].End, "from its own fix, not the navaid")
	assert.Zero(t, legs[2].End, "a distance from nothing named")
}

// Arctic Bay's EMETO1: the export writes 128 and that it is not true, and the
// field's CIFP file writes 128T.
func TestAFieldThatPublishesTrueCoursesIsReadSoFromTheExportToo(t *testing.T) {
	const rows = "SID:010,4,EMETO1,RW13, , , , ,    , ,   ,VA, , , , , ,      ,    ,    ,%s,    ,+,00600,     ,18000, ,   ,    ,   , , , , , , , , ;\n"
	for course, want := range map[string]contract.ProcedureLeg{
		"128T": {Path: "VA", TrueCourseDeg: 128, AltitudeFt: 600, AltitudeRule: "+"},
		"1280": {Path: "VA", CourseDeg: 128, AltitudeFt: 600, AltitudeRule: "+"},
	} {
		root := installation(t, smallField)
		custom := filepath.Join(root, "Custom Data")
		export := procedureExport(t,
			`INSERT INTO approach VALUES (1, 'CTST', 'RW13', '13', 'GPS', 'D', 'EMETO1')`,
			`INSERT INTO approach_leg (approach_id, is_missed, type, course, is_true_course, alt_descriptor, altitude1) VALUES (1, 0, 'VA', 128, 0, '+', 600)`)
		body, err := os.ReadFile(export)
		require.NoError(t, err)
		for path, content := range map[string][]byte{
			filepath.Join(custom, "little_navmap_db", "little_navmap_navigraph.sqlite"): body,
			filepath.Join(custom, "CIFP", "CTST.dat"):                                   fmt.Appendf(nil, rows, course),
		} {
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, content, 0o600))
		}
		store := newMemoryStore()
		require.Equal(t, 1, build(t, root, store, "console-a").Manifest.Counts["navigraph_procedures"])
		dataset, err := navdata.Open(context.Background(), store)
		require.NoError(t, err)
		airport, found, err := dataset.Airport(context.Background(), "CTST")
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, want, airport.Procedures[0].Segments[0].Legs[0], course)
	}
}
