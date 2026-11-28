package store

import (
	"database/sql"
	"math/big"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

func config(from, to string, levels ...engine.Level) engine.Emergency {
	return engine.Emergency{From: from, To: to, Percent: rat("50"), Levels: levels}
}

func TestDeclareRevokeAndRedeclareAnEmergency(t *testing.T) {
	db := open(t)
	all := []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion}

	first, err := db.DeclareEmergency(config("2026-05", "2026-08", all...), "Pasivos pendientes de la administración anterior")
	if err != nil {
		t.Fatal(err)
	}

	active, err := db.ActiveEmergency("2026-06")
	if err != nil || active == nil || active.Percent.Cmp(rat("50")) != 0 || len(active.Levels) != 3 {
		t.Fatalf("la emergencia debía estar vigente en junio: %+v %v", active, err)
	}

	for _, month := range []string{"2026-04", "2026-09"} {
		if active, _ := db.ActiveEmergency(month); active != nil {
			t.Errorf("%s está fuera de la emergencia", month)
		}
	}

	// Nunca dos vigentes que se solapen en meses.
	if _, err := db.DeclareEmergency(config("2026-08", "2026-10", engine.LevelDistrict), "Una segunda emergencia que se solapa"); err == nil {
		t.Error("una emergencia que se solapa debía rechazarse")
	}

	if _, err := db.DeclareEmergency(config("2026-09", "2026-10", engine.LevelDistrict), "Una emergencia posterior sin solape"); err != nil {
		t.Errorf("sin solape debía aceptarse: %v", err)
	}

	// Cambiar una emergencia es revocarla y declarar otra.
	if err := db.RevokeEmergency(first, "Se corrige el porcentaje de la emergencia"); err != nil {
		t.Fatal(err)
	}

	if active, _ := db.ActiveEmergency("2026-06"); active != nil {
		t.Error("una emergencia revocada ya no está vigente")
	}

	if err := db.RevokeEmergency(first, "Revocarla otra vez no se puede"); err == nil {
		t.Error("revocar dos veces debía fallar")
	}

	if _, err := db.DeclareEmergency(config("2026-05", "2026-08", all...), "La misma emergencia con otro porcentaje"); err != nil {
		t.Errorf("tras revocar se puede declarar otra: %v", err)
	}

	records, err := db.Emergencies()
	if err != nil || len(records) != 3 {
		t.Fatalf("la historia debía conservar las tres: %d %v", len(records), err)
	}

	revoked := 0

	for _, record := range records {
		if record.Revoked {
			revoked++

			if record.RevokedReason == "" {
				t.Error("una revocada guarda su motivo")
			}
		}
	}

	if revoked != 1 {
		t.Errorf("revocadas: %d", revoked)
	}
}

func TestDeclareEmergencyRejectsBadData(t *testing.T) {
	db := open(t)

	cases := map[string]struct {
		emergency engine.Emergency
		reason    string
	}{
		"motivo corto":    {config("2026-05", "2026-08", engine.LevelSector), "corto"},
		"sin niveles":     {config("2026-05", "2026-08"), "Motivo de prueba válido"},
		"la nación":       {config("2026-05", "2026-08", engine.LevelNation), "Motivo de prueba válido"},
		"fin antes":       {config("2026-08", "2026-05", engine.LevelSector), "Motivo de prueba válido"},
		"porcentaje 0":    {engine.Emergency{From: "2026-05", To: "2026-08", Percent: rat("0"), Levels: []engine.Level{engine.LevelSector}}, "Motivo de prueba válido"},
		"mes mal escrito": {config("2026-5", "2026-08", engine.LevelSector), "Motivo de prueba válido"},
	}

	for name, c := range cases {
		if _, err := db.DeclareEmergency(c.emergency, c.reason); err == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}

	if records, _ := db.Emergencies(); len(records) != 0 {
		t.Errorf("los rechazos no deben guardar nada: %d", len(records))
	}
}

func TestEmergencyAppliesToAStoredMonth(t *testing.T) {
	db := open(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.DeclareEmergency(config("2026-01", "2026-01", engine.LevelSector, engine.LevelDistrict, engine.LevelRegion), "Emergencia de enero para la prueba"); err != nil {
		t.Fatal(err)
	}

	report, err := db.Report("2026-01")
	if err != nil {
		t.Fatal(err)
	}

	active, _ := db.ActiveEmergency("2026-01")

	result, err := report.Emergency(*active, "2026-01")
	if err != nil {
		t.Fatal(err)
	}

	// Diezmos 3000 → sector 750, distrito 225, región 405. El 50 % se redirige: 375 + 112,5 + 202,5.
	if result.ToNation.Cmp(rat("690")) != 0 {
		t.Errorf("a la nación: %s", result.ToNation.FloatString(2))
	}
}

func TestSetConvention(t *testing.T) {
	db := open(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	if err := db.SetConvention("2026-01", engine.LevelRegion); err != nil {
		t.Fatal(err)
	}

	report, err := db.Report("2026-01")
	if err != nil || report.Config.Rules.ConventionLevel != engine.LevelRegion {
		t.Errorf("el nivel debía quedar en región: %v %v", report.Config.Rules.ConventionLevel, err)
	}

	if err := db.SetConvention("2026-01", engine.LevelSector); err == nil {
		t.Error("la convención no puede ir al sector")
	}

	if err := db.SetConvention("2026-12", engine.LevelRegion); err == nil {
		t.Error("un mes que no está guardado debía rechazarse")
	}
}

// Una base creada con la versión 1 se actualiza sin perder lo que tiene.
func TestMigrationFromVersionOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vieja.sqlite")

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}

	for _, statement := range []string{schemaV1, "INSERT INTO months(month, usd, cop) VALUES ('2026-01', '500', '5')", "PRAGMA user_version = 1"} {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}

	_ = raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	var version int
	if err := db.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Errorf("versión %d y debía ser %d: %v", version, SchemaVersion, err)
	}

	if months, _ := db.Months(); len(months) != 1 || months[0].Month != "2026-01" {
		t.Errorf("la migración no debía perder los meses: %+v", months)
	}

	if _, err := db.DeclareEmergency(config("2026-05", "2026-08", engine.LevelSector), "Emergencia en una base migrada"); err != nil {
		t.Errorf("la tabla de emergencias debía existir: %v", err)
	}
}

func TestDeduccionEspecialGuardaElNombreQueLeDioLaTesoreria(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	rate := big.NewRat(50, 1)
	if _, err := db.DeclareEmergency(engine.Emergency{From: "2027-01", To: "2027-03", Percent: rate, Levels: []engine.Level{engine.LevelSector}, Name: "  Emergencia   económica "}, "Motivo de la deducción especial"); err != nil {
		t.Fatal(err)
	}

	records, err := db.Emergencies()
	if err != nil || len(records) != 1 || records[0].Emergency.Name != "Emergencia económica" {
		t.Fatalf("el nombre debía guardarse normalizado: %+v %v", records, err)
	}

	long := strings.Repeat("A", 61)
	if _, err := db.DeclareEmergency(engine.Emergency{From: "2027-05", To: "2027-06", Percent: rate, Levels: []engine.Level{engine.LevelSector}, Name: long}, "Motivo de la deducción especial"); err == nil {
		t.Fatal("un nombre de más de 60 caracteres debía rechazarse")
	}
}
