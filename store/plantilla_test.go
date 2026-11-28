package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
)

func readSample(t *testing.T) *plantilla.Sheet {
	t.Helper()

	path := filepath.Join(t.TempDir(), "plantilla.xlsx")
	sample.Write(t, path, sample.Options{Month: "2026-11", GroupNames: map[int]string{7: "EVANGELISMO SECTORIAL"}}, []sample.Row{
		{Church: "A", Code: "M1", ID: "100", Type: "Titular", Pastor: "UNO", Amounts: map[int]any{sample.Cell(0, 0): 1000, sample.Cell(0, 1): 2, sample.Cell(7, 2): 500}},
		{Church: "B", Code: "M2", ID: "200", Type: "Titular", Pastor: "DOS", Method: "EFECTIVO", Amounts: map[int]any{sample.Cell(0, 2): 5000, sample.Cell(4, 0): 300, sample.Cell(3, 0): 40}},
		{Church: "C", Code: "M3", ID: "300", Type: "Adjunto", Pastor: "TRES"},
	})

	sheet, err := plantilla.Read(path)
	if err != nil {
		t.Fatal(err)
	}

	return sheet
}

func settings() MonthSettings {
	return MonthSettings{Month: "2026-11", USD: "500", COP: "5", ConventionLevel: engine.LevelRegion, TemporaryLevels: map[engine.Key]engine.Level{engine.Temporal1: engine.LevelSector}}
}

func TestImportPlantillaThenReport(t *testing.T) {
	db := open(t)

	if err := db.ImportPlantilla(readSample(t), settings()); err != nil {
		t.Fatal(err)
	}

	report, err := db.Report("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	// Tres pastores, el tercero sin montos, en el orden de la plantilla y por cédula.
	if len(report.Rows) != 3 || report.Rows[0].ID != "100" || report.Rows[2].ID != "300" {
		t.Fatalf("filas: %+v", report.Rows)
	}

	// UNO: 1000 + 2 × 500 = 2000. DOS: 5000 ÷ 5 = 1000. Total de diezmos 3000.
	for key, want := range map[engine.Key]string{engine.Diezmos: "3000", engine.UnicaSectorial: "300", engine.Convencion: "40", engine.Temporal1: "100"} {
		if report.Totals[key].Cmp(rat(want)) != 0 {
			t.Errorf("%s: %s y debía ser %s", key, report.Totals[key].FloatString(4), want)
		}
	}

	// La convención se eligió regional: va completa a la región. La colecta de la casilla 1 se eligió del sector.
	equal := func(label string, got interface{ FloatString(int) string }, want string) {
		if got.FloatString(2) != want {
			t.Errorf("%s: %s y debía ser %s", label, got.FloatString(2), want)
		}
	}

	equal("convención en la región", report.Amount(engine.LevelRegion, string(engine.Convencion)), "40.00")
	equal("casilla 1 en el sector", report.Amount(engine.LevelSector, string(engine.Temporal1)), "100.00")
	equal("sector", report.ByLevel[engine.LevelSector], "1150.00") // 750 de diezmos + 300 de Única + 100 de la casilla 1

	if name := report.Config.Rules.Temporaries[engine.Temporal1].Name; name != "EVANGELISMO SECTORIAL" {
		t.Errorf("la casilla 1 conserva el nombre que le puso el tesorero: %q", name)
	}
}

func TestImportPlantillaRequiresWhatTheSheetDoesNotCarry(t *testing.T) {
	db := open(t)

	noLevel := settings()
	noLevel.TemporaryLevels = nil

	if err := db.ImportPlantilla(readSample(t), noLevel); err == nil || !strings.Contains(err.Error(), "nivel de las colectas temporales") {
		t.Errorf("una colecta sin nivel debía rechazarse: %v", err)
	}

	noRate := settings()
	noRate.USD = ""

	if err := db.ImportPlantilla(readSample(t), noRate); err == nil || !strings.Contains(err.Error(), "tasa del dólar") {
		t.Errorf("dólares sin tasa debían rechazarse: %v", err)
	}

	sector := settings()
	sector.ConventionLevel = engine.LevelSector

	if err := db.ImportPlantilla(readSample(t), sector); err == nil {
		t.Error("la convención no puede quedarse en el sector")
	}

	bad := settings()
	bad.Month = "noviembre"

	if err := db.ImportPlantilla(readSample(t), bad); err == nil {
		t.Error("un mes que no es AAAA-MM debía rechazarse")
	}

	if months, _ := db.Months(); len(months) != 0 {
		t.Errorf("los rechazos no deben dejar nada guardado: %+v", months)
	}
}

func TestImportPlantillaIsRepeatableAndDoesNotTouchTheBook(t *testing.T) {
	db := open(t)

	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		if err := db.ImportPlantilla(readSample(t), settings()); err != nil {
			t.Fatal(err)
		}
	}

	months, _ := db.Months()
	if len(months) != 3 || months[2].Month != "2026-11" || months[2].Entries != 6 {
		t.Errorf("importar la plantilla dos veces debía dejar un solo mes de noviembre con 6 líneas: %+v", months)
	}

	// Volver a importar el libro no borra noviembre.
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	if months, _ = db.Months(); len(months) != 3 || months[2].Entries != 6 {
		t.Errorf("el libro no debía tocar un mes de la plantilla: %+v", months)
	}

	// Y el libro no puede pisar un mes que ya vino de la plantilla.
	clash := sampleBook()
	clash.Months[0].Month = "2026-11"

	for i := range clash.Entries {
		clash.Entries[i].Month = "2026-11"
	}

	if err := db.ImportBook(clash); err == nil {
		t.Error("el libro no debía poder reemplazar un mes cargado desde la plantilla")
	}

	// Ni la plantilla puede pisar un mes que vino del libro.
	over := settings()
	over.Month = "2026-01"

	if err := db.ImportPlantilla(readSample(t), over); err == nil {
		t.Error("la plantilla no debía poder reemplazar un mes que vino del libro")
	}

	if _, err := db.Report("2026-01"); err != nil && !errors.Is(err, engine.ErrMissingRate) {
		t.Errorf("enero debía seguir intacto: %v", err)
	}
}

func TestRosterDevuelveLosPastoresDelUltimoMesCargado(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if roster, month, err := db.Roster(); err != nil || len(roster) != 0 || month != "" {
		t.Fatalf("sin plantillas no hay lista: %v %q %v", roster, month, err)
	}

	for _, month := range []string{"2026-10", "2026-11"} {
		if _, err := db.db.Exec("INSERT INTO months(month) VALUES (?)", month); err != nil {
			t.Fatal(err)
		}
	}

	insert := func(month, cedula, pastor string, position int) {
		if _, err := db.db.Exec("INSERT INTO report_rows(month, cedula, position, church, church_code, kind, pastor, method, bank, reference, paid_on) VALUES (?, ?, ?, 'TEMPLO', 'C1', 'Titular', ?, '', '', '', '')", month, cedula, position, pastor); err != nil {
			t.Fatal(err)
		}
	}

	insert("2026-10", "111111", "VIEJO", 1)
	insert("2026-11", "222222", "SEGUNDO", 2)
	insert("2026-11", "333333", "PRIMERO", 1)

	roster, month, err := db.Roster()
	if err != nil || month != "2026-11" || len(roster) != 2 || roster[0].Pastor != "PRIMERO" || roster[1].Cedula != "222222" {
		t.Fatalf("la lista debía ser la de 2026-11 en su orden: %+v %q %v", roster, month, err)
	}
}
