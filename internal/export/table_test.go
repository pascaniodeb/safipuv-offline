package export

import (
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestWriteKeepsTitleHeadersAndAmounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lista.xlsx")

	err := Write(path, Table{
		Title:   "Única Sectorial 2025",
		Headers: []string{"IGLESIA", "TOTAL", "FIRMA"},
		Rows:    [][]any{{"BARRANCAS", 111000.5, ""}, {"BERLIN", nil, nil}},
	})
	if err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	for cell, want := range map[string]string{"A1": "Única Sectorial 2025", "A3": "IGLESIA", "C3": "FIRMA", "A4": "BARRANCAS", "A5": "BERLIN"} {
		if got, _ := file.GetCellValue(sheetName, cell); got != want {
			t.Errorf("%s: %q y debía ser %q", cell, got, want)
		}
	}

	// El monto sale como número con dos decimales, no como texto.
	if got, _ := file.GetCellValue(sheetName, "B4"); got != "111,000.50" {
		t.Errorf("B4: %q", got)
	}

	if value, _ := file.GetCellValue(sheetName, "B5"); value != "" {
		t.Errorf("una celda vacía debía quedar vacía: %q", value)
	}
}

func TestWriteRejectsMalformedTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mala.xlsx")

	if err := Write(path, Table{Title: "Sin encabezados"}); err == nil {
		t.Error("una tabla sin encabezados debía rechazarse")
	}

	if err := Write(path, Table{Headers: []string{"A", "B"}, Rows: [][]any{{"solo una"}}}); err == nil {
		t.Error("una fila con menos celdas que columnas debía rechazarse")
	}
}
