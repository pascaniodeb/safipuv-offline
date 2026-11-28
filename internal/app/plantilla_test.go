package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}

func openDB(t *testing.T) *store.Store {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "datos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	return db
}

func writeSample(t *testing.T, month string, diezmos any) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "plantilla.xlsx")
	sample.Write(t, path, sample.Options{Month: month, Rates: "500 Bs por dólar y 5 pesos por bolívar"}, []sample.Row{
		{Church: "A", Code: "M1", ID: "100", Type: "Titular", Pastor: "UNO", Amounts: map[int]any{sample.Cell(0, 0): diezmos}},
		{Church: "B", Code: "M2", ID: "200", Type: "Titular", Pastor: "DOS", Method: "EFECTIVO", Amounts: map[int]any{sample.Cell(0, 0): 50}},
	})

	return path
}

func TestImportPlantillaCountsCreatedUpdatedUnchanged(t *testing.T) {
	db := openDB(t)

	options := func(file string) PlantillaOptions {
		return PlantillaOptions{File: file, Convention: "nation"}
	}

	// Primera importación: todo creado.
	summary, err := ImportPlantilla(db, options(writeSample(t, "2026-11", 1000)))
	if err != nil {
		t.Fatal(err)
	}

	if summary.Month != "2026-11" || summary.Pastors != 2 || summary.Created != 2 || summary.Updated != 0 || summary.Unchanged != 0 {
		t.Fatalf("primera importación: %+v", summary)
	}

	// La misma plantilla otra vez: todo sin cambios.
	summary, err = ImportPlantilla(db, options(writeSample(t, "2026-11", 1000)))
	if err != nil {
		t.Fatal(err)
	}

	if summary.Created != 0 || summary.Updated != 0 || summary.Unchanged != 2 {
		t.Fatalf("reimportar igual: %+v", summary)
	}

	// Cambiando un monto: uno actualizado y otro sin cambios.
	summary, err = ImportPlantilla(db, options(writeSample(t, "2026-11", 1600)))
	if err != nil {
		t.Fatal(err)
	}

	if summary.Created != 0 || summary.Updated != 1 || summary.Unchanged != 1 {
		t.Fatalf("reimportar con cambio: %+v", summary)
	}

	// Un error de datos rechaza el lote entero y no toca lo guardado.
	bad := filepath.Join(t.TempDir(), "rota.xlsx")
	if err := writeFile(bad, "no es un zip"); err != nil {
		t.Fatal(err)
	}

	if _, err := ImportPlantilla(db, options(bad)); err == nil {
		t.Fatal("una plantilla rota debía fallar")
	}

	report, err := db.Report("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	if report.Totals[engine.Diezmos].Cmp(engine.MustAmount("1650")) != 0 {
		t.Errorf("tras el rechazo, el mes debió quedar como estaba: %s", report.Totals[engine.Diezmos].FloatString(2))
	}
}

func TestMonthLabelAndLevelLabel(t *testing.T) {
	if got := MonthLabel("2026-11"); got != "noviembre de 2026" {
		t.Errorf("MonthLabel: %q", got)
	}

	if got := MonthLabel("2026-13"); got != "2026-13" {
		t.Errorf("un mes inválido se devuelve tal cual: %q", got)
	}

	for level, want := range map[string]string{"sector": "Sector", "district": "Distrito", "region": "Región", "nation": "Nacional"} {
		if got := LevelLabel(level); got != want {
			t.Errorf("LevelLabel(%s): %q", level, got)
		}
	}
}
