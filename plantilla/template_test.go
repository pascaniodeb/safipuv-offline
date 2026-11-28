package plantilla

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"
)

func writeTemplate(t *testing.T, options TemplateOptions) string {
	t.Helper()

	data, err := WriteTemplate(options)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "plantilla.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// La plantilla que descarga el tesorero debe leerse con el mismo lector que la importa.
func TestLaPlantillaDescargadaSeLeeConElImportador(t *testing.T) {
	path := writeTemplate(t, TemplateOptions{Month: "2026-12", Rows: []TemplateRow{
		{Church: "TEMPLO UNO", Code: "M05A1990C0005", Cedula: "10133547", Kind: "Titular", Pastor: "ANA PEREZ"},
		{Church: "TEMPLO UNO", Code: "M05A1990C0005", Cedula: "21551267", Kind: "Adjunto", Pastor: "JUAN LOPEZ"},
	}})

	sheet, err := Read(path)
	if err != nil {
		t.Fatalf("el importador no pudo leer la plantilla: %v", err)
	}

	if sheet.Month != "2026-12" || len(sheet.Rows) != 2 || len(sheet.Issues) != 0 {
		t.Fatalf("lectura inesperada: mes %q, %d filas, %d avisos %v", sheet.Month, len(sheet.Rows), len(sheet.Issues), sheet.Issues)
	}

	if first := sheet.Rows[0]; first.ID != "10133547" || first.Pastor != "ANA PEREZ" || first.Type != "Titular" || first.Church != "TEMPLO UNO" || first.ChurchCode != "M05A1990C0005" {
		t.Errorf("la primera fila no coincide: %+v", first)
	}

	if len(sheet.Rows[0].Amounts) != 0 {
		t.Error("una plantilla en blanco no debe traer montos")
	}
}

func TestLaPlantillaTraeLasTresHojasListasYFormulas(t *testing.T) {
	path := writeTemplate(t, TemplateOptions{Month: "2026-12", Rows: []TemplateRow{{Church: "A", Code: "C1", Cedula: "10133547", Kind: "Titular", Pastor: "ANA"}}})

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	for _, name := range []string{"REPORTES", "INSTRUCCIONES", "LISTAS"} {
		if idx, _ := file.GetSheetIndex(name); idx < 0 {
			t.Errorf("falta la hoja %s", name)
		}
	}

	// Fórmula del total de la fila y de la fila de totales.
	if formula, _ := file.GetCellFormula("REPORTES", "AO3"); formula == "" {
		t.Error("la fila debía traer la fórmula de su total en bolívares")
	}

	if formula, _ := file.GetCellFormula("REPORTES", "K4"); formula != "SUM(K3:K3)" {
		t.Errorf("la fila TOTAL debía sumar las filas: %q", formula)
	}

	if value, _ := file.GetCellValue("REPORTES", "F4"); value != "TOTAL" {
		t.Errorf("la fila de totales debía decir TOTAL: %q", value)
	}

	if bank, _ := file.GetCellValue("LISTAS", "A9"); bank != "0134 · BANESCO" {
		t.Errorf("la lista de bancos no coincide: %q", bank)
	}
}

func TestLaPlantillaSinPastoresTambienSeLee(t *testing.T) {
	data, err := WriteTemplate(TemplateOptions{})
	if err != nil || len(data) == 0 {
		t.Fatalf("una plantilla sin pastores debía generarse: %v", err)
	}
}
