package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// writeEntries arma un archivo con la hoja ASIENTOS de la plantilla de contabilidad y las filas dadas.
func writeEntries(t *testing.T, rows [][]any) string {
	t.Helper()

	data, err := AccountingTemplate()
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "asientos.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for i, row := range rows {
		for col, value := range row {
			cell, _ := excelize.CoordinatesToCellName(col+1, i+2)
			if err := file.SetCellValue("ASIENTOS", cell, value); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := file.Save(); err != nil {
		t.Fatal(err)
	}

	_ = file.Close()

	return path
}

func TestLaPlantillaDeContabilidadTraeHojasYCuentas(t *testing.T) {
	data, err := AccountingTemplate()
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "p.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	for _, name := range []string{"ASIENTOS", "INSTRUCCIONES", "CUENTAS"} {
		if idx, _ := file.GetSheetIndex(name); idx < 0 {
			t.Errorf("falta la hoja %s", name)
		}
	}

	if got, _ := file.GetCellValue("ASIENTOS", "A1"); got != "CÓDIGO" {
		t.Errorf("encabezado: %q", got)
	}

	if first, _ := file.GetCellValue("CUENTAS", "A1"); first != "I-101" {
		t.Errorf("la primera cuenta asentable debía ser I-101 (la apertura no se asienta): %q", first)
	}

	if name, _ := file.GetCellValue("CUENTAS", "B1"); name != "Diezmos" {
		t.Errorf("la lista debía traer el nombre de la cuenta: %q", name)
	}
}

func TestImportarAsientosRegistraTodosYSoloSiTodosSonValidos(t *testing.T) {
	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{File: writeSample(t, "2026-11", 1000), Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	good := writeEntries(t, [][]any{
		{"E-121", "15/11/2026", "Pago de la deducción distrital", "REF-1", 1234.56, 0, 0},
		{"E-122 · Deducción regional", "2026-11-20", "Pago regional", "REF-2", "1.000,50", "", ""},
		{"i-108", 46351, "", "", 0.1 + 0.2, 5, ""}, // ruido de coma flotante y fecha como número de Excel
		{}, // fila en blanco: se ignora
	})

	result, err := ImportPostings(db, "2026-11", good)
	if err != nil || result.Count != 3 || len(result.Problems) != 0 {
		t.Fatalf("debían registrarse 3 asientos: %+v %v", result, err)
	}

	postings, err := db.Postings("2026-11")
	if err != nil || len(postings) != 3 {
		t.Fatalf("debían quedar 3 asientos guardados: %d %v", len(postings), err)
	}

	if postings[0].Code != "E-121" || postings[0].Date != "2026-11-15" || postings[0].Amount.VES.FloatString(2) != "1234.56" {
		t.Errorf("primer asiento: %+v", postings[0])
	}

	if postings[1].Code != "E-122" || postings[1].Amount.VES.FloatString(2) != "1000.50" {
		t.Errorf("segundo asiento: %+v", postings[1])
	}

	if postings[2].Amount.VES.FloatString(2) != "0.30" || postings[2].Amount.USD.FloatString(2) != "5.00" {
		t.Errorf("el ruido de coma flotante debía quedar en 0,30: %+v", postings[2])
	}
}

func TestImportarAsientosConErroresNoGuardaNadaYDiceLasFilas(t *testing.T) {
	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{File: writeSample(t, "2026-11", 1000), Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	bad := writeEntries(t, [][]any{
		{"E-121", "15/11/2026", "Bien", "", 100, 0, 0},
		{"X-999", "15/11/2026", "Cuenta inventada", "", 100, 0, 0},
		{"E-121", "15/12/2026", "Fecha de otro mes", "", 100, 0, 0},
		{"E-121", "no es fecha", "Fecha mala", "", 100, 0, 0},
		{"E-121", "", "Monto con tres decimales", "", 1.234, 0, 0},
		{"E-121", "", "Sin montos", "", 0, 0, 0},
		{"E-121", "", "Monto negativo", "", -5, 0, 0},
		{"E-121", "", "Texto en el monto", "", "mucho", 0, 0},
		{"I-100", "", "La apertura no se asienta", "", 100, 0, 0},
	})

	result, err := ImportPostings(db, "2026-11", bad)
	if err != nil || result.Count != 0 {
		t.Fatalf("con errores no debía registrarse nada: %+v %v", result, err)
	}

	joined := strings.Join(result.Problems, "\n")

	for _, want := range []string{"Fila 3:", "Fila 5:", "Fila 6:", "Fila 7:", "Fila 8:", "Fila 9:", "Fila 10:", "no se puede asentar", "no está en su mes", "fecha inválida", "más de dos decimales", "ningún monto", "negativos", "monto inválido"} {
		if !strings.Contains(joined, want) {
			t.Errorf("faltó %q en los problemas:\n%s", want, joined)
		}
	}

	if strings.Contains(joined, "Fila 2:") {
		t.Error("la fila 2 estaba bien y no debía salir como problema")
	}

	if postings, _ := db.Postings("2026-11"); len(postings) != 0 {
		t.Errorf("no debía quedar ningún asiento guardado: %d", len(postings))
	}
}

func TestImportarAsientosRechazaUnArchivoQueNoEsLaPlantilla(t *testing.T) {
	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{File: writeSample(t, "2026-11", 1000), Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	// La plantilla de reportes no es la de contabilidad.
	if _, err := ImportPostings(db, "2026-11", writeSample(t, "2026-11", 1000)); err == nil {
		t.Error("un archivo de otra plantilla debía rechazarse")
	}

	if _, err := ImportPostings(db, "2026-11", filepath.Join(t.TempDir(), "no-existe.xlsx")); err == nil {
		t.Error("un archivo inexistente debía rechazarse")
	}

	if _, err := ImportPostings(db, "no-es-mes", writeEntries(t, nil)); err == nil {
		t.Error("un mes inválido debía rechazarse")
	}

	if _, err := ImportPostings(db, "2026-11", writeEntries(t, nil)); err == nil {
		t.Error("una plantilla sin asientos debía avisar que no trae ninguno")
	}

	// Un mes que no existe en la base.
	if result, err := ImportPostings(db, "2027-05", writeEntries(t, [][]any{{"E-121", "", "x", "", 10, 0, 0}})); err != nil || len(result.Problems) == 0 {
		t.Errorf("un mes inexistente debía dar un problema claro: %+v %v", result, err)
	}
}
