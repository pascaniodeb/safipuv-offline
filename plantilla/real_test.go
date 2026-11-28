package plantilla

import (
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

// Con la plantilla real de v4 (SAFIPUV_PLANTILLA=ruta): se le anotan montos en una copia y se comprueba que cada
// uno cae en su ofrenda y su moneda. El archivo real lleva cédulas y nombres: no está en el repositorio.
func TestRealTemplateAmountsLandInTheRightColumns(t *testing.T) {
	source := os.Getenv("SAFIPUV_PLANTILLA")
	if source == "" {
		t.Skip("SAFIPUV_PLANTILLA no está definida: prueba omitida")
	}

	copyPath := filepath.Join(t.TempDir(), "copia.xlsx")

	file, err := excelize.OpenFile(source)
	if err != nil {
		t.Fatal(err)
	}

	// (fila, columna) → valor: K diezmos VES, L diezmos USD, M diezmos COP, T convención VES, AL ofrenda 3 VES, AN ofrenda 3 COP
	for cell, value := range map[string]float64{"K3": 11.5, "L3": 2, "M3": 30000, "T4": 7, "AL5": 3, "AN5": 9000, "W44": 100} {
		if err := file.SetCellValue("REPORTES", cell, value); err != nil {
			t.Fatal(err)
		}
	}

	if err := file.SaveAs(copyPath); err != nil {
		t.Fatal(err)
	}

	_ = file.Close()

	sheet, err := Read(copyPath)
	if err != nil {
		t.Fatal(err)
	}

	if len(sheet.Rows) != 42 {
		t.Errorf("pastores: %d", len(sheet.Rows))
	}

	if sheet.Month == "" || sheet.USD == "" || sheet.COP == "" {
		t.Errorf("la plantilla debía traer mes y tasas en sus instrucciones: %q %q %q", sheet.Month, sheet.USD, sheet.COP)
	}

	ids := map[string]bool{}
	for _, row := range sheet.Rows {
		if ids[row.ID] {
			t.Errorf("cédula repetida: %s", row.ID)
		}

		ids[row.ID] = true
	}

	text := func(value *big.Rat) string {
		if value == nil {
			return ""
		}

		return value.FloatString(1)
	}

	check := func(row int, key engine.Key, ves, usd, cop string) {
		t.Helper()

		got := sheet.Rows[row].Amounts[key]
		if text(got.VES) != ves || text(got.USD) != usd || text(got.COP) != cop {
			t.Errorf("fila %d %s: se esperaba VES %q, USD %q, COP %q y salió %q, %q, %q", row+3, key, ves, usd, cop, text(got.VES), text(got.USD), text(got.COP))
		}
	}

	check(0, engine.Diezmos, "11.5", "2.0", "30000.0")
	check(1, engine.Convencion, "7.0", "", "")
	check(2, engine.Temporal3, "3.0", "", "9000.0")
	check(41, engine.UnicaSectorial, "100.0", "", "")

	if len(sheet.Issues) != 0 {
		t.Errorf("hallazgos: %v", sheet.Issues)
	}
}
