package plantilla

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
)

func write(t *testing.T, options sample.Options, rows []sample.Row) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "plantilla.xlsx")
	sample.Write(t, path, options, rows)

	return path
}

func TestReadAmountsIdentityAndInstructions(t *testing.T) {
	path := write(t, sample.Options{
		Month: "2026-11", Rates: "Tasa oficial al 25/11/2026, último día con tasa del mes: 922.5637 Bs por dólar y 3.893531 pesos por bolívar.",
		GroupNames: map[int]string{8: "EVANGELISMO SECTORIAL"},
	}, []sample.Row{
		{
			Church: "BARRANCAS", Code: "M05A1990C0005", ID: "10133547", Type: "Titular", Pastor: "ANA PEREZ", Method: "transferencia", Bank: "BANESCO", Reference: "123", PaidOn: "2026-11-20",
			Amounts: map[int]any{sample.Cell(0, 0): 100.5, sample.Cell(0, 2): 34000, sample.Cell(3, 1): 12, sample.Cell(8, 2): 10000, sample.Cell(1, 0): "-"},
		},
		{Church: "BARRANCAS", Code: "M05A1990C0005", ID: "21551267", Type: "Adjunto", Pastor: "JUAN LOPEZ"},
	})

	sheet, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}

	if sheet.Month != "2026-11" || sheet.USD != "922.5637" || sheet.COP != "3.893531" {
		t.Errorf("instrucciones: mes %q, tasas %q y %q", sheet.Month, sheet.USD, sheet.COP)
	}

	if len(sheet.Rows) != 2 || len(sheet.Issues) != 0 {
		t.Fatalf("filas %d, hallazgos %v", len(sheet.Rows), sheet.Issues)
	}

	first := sheet.Rows[0]
	if first.ID != "10133547" || first.Church != "BARRANCAS" || first.Type != "Titular" || first.Method != "TRANSFERENCIA" || first.Bank != "BANESCO" || first.Line != 3 {
		t.Errorf("identidad y pago: %+v", first)
	}

	diezmos := first.Amounts[engine.Diezmos]
	if diezmos.VES.FloatString(1) != "100.5" || diezmos.COP.FloatString(0) != "34000" || diezmos.USD != nil {
		t.Errorf("diezmos: %+v", diezmos)
	}

	if first.Amounts[engine.Convencion].USD.FloatString(0) != "12" {
		t.Errorf("convención: %+v", first.Amounts[engine.Convencion])
	}

	if _, has := first.Amounts[engine.PoderDelUno]; has {
		t.Error("un guion no es un monto")
	}

	if first.Amounts[engine.Temporal2].COP.FloatString(0) != "10000" {
		t.Errorf("casilla 2: %+v", first.Amounts[engine.Temporal2])
	}

	if sheet.Names[engine.Temporal2] != "EVANGELISMO SECTORIAL" || sheet.Names[engine.Temporal1] != "" {
		t.Errorf("nombres de las casillas: %v", sheet.Names)
	}

	if len(sheet.Rows[1].Amounts) != 0 {
		t.Error("el pastor sin montos debía salir igual, sin montos")
	}
}

func TestReadFlagsWhatLooksWrongWithoutDroppingIt(t *testing.T) {
	path := write(t, sample.Options{}, []sample.Row{
		{Church: "A", ID: "1", Type: "Titular", Pastor: "UNO", Method: "TRANSFERENCIA", Amounts: map[int]any{sample.Cell(0, 0): 10}},
		{Church: "B", ID: "1", Type: "Titular", Pastor: "REPETIDO", Amounts: map[int]any{sample.Cell(0, 0): 10}},
		{Church: "C", ID: "", Type: "Titular", Pastor: "SIN CEDULA"},
		{Church: "D", ID: "4", Type: "Titular", Pastor: "CUATRO", Method: "TRUEQUE", Amounts: map[int]any{sample.Cell(0, 0): 5, sample.Cell(1, 0): "abc", sample.Cell(2, 0): -3}},
	})

	sheet, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(sheet.Rows) != 2 {
		t.Fatalf("debían quedar los pastores uno y cuatro: %d", len(sheet.Rows))
	}

	all := ""
	for _, issue := range sheet.Issues {
		all += issue.Message + "\n"
	}

	for _, fragment := range []string{"transferencia pide banco", "ya aparece en la fila 3", "no tiene cédula", "forma de pago desconocida", "monto inválido", "monto negativo"} {
		if !strings.Contains(all, fragment) {
			t.Errorf("faltó el hallazgo %q:\n%s", fragment, all)
		}
	}

	if _, has := sheet.Rows[1].Amounts[engine.PoderDelUno]; has {
		t.Error("el monto inválido no debía guardarse")
	}
}

func TestReadRefusesAnotherLayout(t *testing.T) {
	path := write(t, sample.Options{GroupNames: map[int]string{2: "OTRA COSA"}}, []sample.Row{{ID: "1", Pastor: "UNO"}})

	if _, err := Read(path); err == nil || !strings.Contains(err.Error(), "formato esperado") {
		t.Errorf("una plantilla con otro orden de ofrendas debía rechazarse: %v", err)
	}

	if _, err := Read(filepath.Join(t.TempDir(), "no-existe.xlsx")); err == nil {
		t.Error("un archivo que no existe debía fallar")
	}

	if _, err := Read(write(t, sample.Options{}, nil)); err == nil {
		t.Error("una plantilla sin pastores debía fallar")
	}
}
