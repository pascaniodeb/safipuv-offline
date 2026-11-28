package contabilidad

import (
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

func rat(text string) *big.Rat {
	value, _ := new(big.Rat).SetString(text)

	return value
}

func template(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "plantilla.xlsx")
	sample.WriteAccounting(t, path, legacy.V4SectorCodes())

	return path
}

func statement() Statement {
	return Statement{
		Sector: "TÁCHIRA SUR 1", From: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
		Lines: []Line{
			{Code: "I-100", Reference: "-", VES: rat("118"), USD: rat("17.26"), COP: rat("16797700.87")},
			{Code: "I-101", COP: rat("5714703.07"), USD: rat("12.5")},
			{Code: "E-121", Reference: "47460", COP: rat("448000")},
			{Code: "E-123", Reference: "EMERGENCIA", USD: rat("1398")},
		},
	}
}

func TestWriteThenReadRoundTrips(t *testing.T) {
	out := filepath.Join(t.TempDir(), "noviembre.xlsx")

	if err := Write(template(t), out, statement()); err != nil {
		t.Fatal(err)
	}

	read, err := Read(out)
	if err != nil {
		t.Fatal(err)
	}

	if read.Sector != "TÁCHIRA SUR 1" || !read.From.Equal(statement().From) || !read.To.Equal(statement().To) {
		t.Errorf("encabezado: %+v", read)
	}

	if len(read.Lines) != 4 {
		t.Fatalf("cuentas: %+v", read.Lines)
	}

	byCode := map[string]Line{}
	for _, line := range read.Lines {
		byCode[line.Code] = line
	}

	if line := byCode["I-100"]; line.VES.Cmp(rat("118")) != 0 || line.COP.Cmp(rat("16797700.87")) != 0 {
		t.Errorf("I-100: %+v", line)
	}

	if line := byCode["E-121"]; line.Reference != "47460" || line.COP.Cmp(rat("448000")) != 0 || line.VES != nil {
		t.Errorf("E-121: %+v", line)
	}

	if line := byCode["E-123"]; line.USD.Cmp(rat("1398")) != 0 {
		t.Errorf("E-123: %+v", line)
	}

	// Las fórmulas de totales y saldos de la hoja oficial se conservan.
	file, err := excelize.OpenFile(out)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	for cell, want := range map[string]string{"D21": "SUBTOTAL(109,D8:D20)", "F46": "SUM(F24:F45)", "F52": "F21-F46"} {
		if got, _ := file.GetCellFormula("Contabilidad Mensual", cell); got != want {
			t.Errorf("%s: la fórmula era %q y quedó %q", cell, want, got)
		}
	}
}

func TestWriteClearsWhatTheCopyHadFromAnotherMonth(t *testing.T) {
	first := filepath.Join(t.TempDir(), "uno.xlsx")
	if err := Write(template(t), first, statement()); err != nil {
		t.Fatal(err)
	}

	second := filepath.Join(t.TempDir(), "dos.xlsx")
	if err := Write(first, second, Statement{Lines: []Line{{Code: "E-142", COP: rat("20000")}}}); err != nil {
		t.Fatal(err)
	}

	read, err := Read(second)
	if err != nil {
		t.Fatal(err)
	}

	if len(read.Lines) != 1 || read.Lines[0].Code != "E-142" {
		t.Errorf("el mes anterior no debía quedar: %+v", read.Lines)
	}
}

func TestWriteRefusesWhatDoesNotBelong(t *testing.T) {
	out := filepath.Join(t.TempDir(), "x.xlsx")

	if err := Write(template(t), out, Statement{Lines: []Line{{Code: "E-143", COP: rat("1")}}}); err == nil || !strings.Contains(err.Error(), "no existe") {
		t.Errorf("E-143 no existe en v4: %v", err)
	}

	if err := Write(template(t), out, Statement{Lines: []Line{{Code: "E-121"}, {Code: "E-121"}}}); err == nil {
		t.Error("una cuenta repetida debía rechazarse")
	}

	if err := Write(filepath.Join(t.TempDir(), "no-existe.xlsx"), out, Statement{}); err == nil {
		t.Error("una hoja que no existe debía fallar")
	}

	if _, err := Read(filepath.Join(t.TempDir(), "no-existe.xlsx")); err == nil {
		t.Error("leer una hoja que no existe debía fallar")
	}
}

func TestReadRefusesAnAmountThatIsNotANumber(t *testing.T) {
	path := template(t)

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := file.SetCellValue("Contabilidad Mensual", "F9", "mucho"); err != nil {
		t.Fatal(err)
	}

	bad := filepath.Join(t.TempDir(), "mala.xlsx")
	if err := file.SaveAs(bad); err != nil {
		t.Fatal(err)
	}

	if _, err := Read(bad); err == nil || !strings.Contains(err.Error(), "no es un número") {
		t.Errorf("un monto que no es número debía fallar: %v", err)
	}
}

// Con la hoja real (SAFIPUV_CONTABILIDAD=ruta): se escribe un mes en una copia y se lee igual.
func TestRealSheetRoundTrips(t *testing.T) {
	source := os.Getenv("SAFIPUV_CONTABILIDAD")
	if source == "" {
		t.Skip("SAFIPUV_CONTABILIDAD no está definida: prueba omitida")
	}

	out := filepath.Join(t.TempDir(), "copia.xlsx")
	if err := Write(source, out, statement()); err != nil {
		t.Fatal(err)
	}

	read, err := Read(out)
	if err != nil {
		t.Fatal(err)
	}

	if len(read.Lines) != 4 || read.Sector != "TÁCHIRA SUR 1" || read.From.Month() != time.November {
		t.Errorf("hoja real: %+v", read)
	}

	file, err := excelize.OpenFile(out)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	if got, _ := file.GetCellFormula("Contabilidad Mensual", "F52"); got != "F21-F46" {
		t.Errorf("la fórmula del saldo en pesos no se conservó: %q", got)
	}

	// Las fechas conservan el formato de la hoja oficial.
	original, err := excelize.OpenFile(source)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = original.Close() }()

	for _, cell := range []string{"D5", "F5", "F8"} {
		before, _ := original.GetCellStyle("Contabilidad Mensual", cell)
		after, _ := file.GetCellStyle("Contabilidad Mensual", cell)

		beforeFormat, _ := original.GetStyle(before)
		afterFormat, _ := file.GetStyle(after)

		if beforeFormat == nil || afterFormat == nil || beforeFormat.NumFmt != afterFormat.NumFmt || beforeFormat.CustomNumFmt != nil != (afterFormat.CustomNumFmt != nil) {
			t.Errorf("%s perdió el formato de la hoja oficial: %+v contra %+v", cell, beforeFormat, afterFormat)
		}
	}
}
