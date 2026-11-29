package app

import (
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pascaniodeb/safipuv-offline/contabilidad"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func ratText(text string) *big.Rat {
	value, _ := new(big.Rat).SetString(text)

	return value
}

// officialSheet llena la hoja oficial de contabilidad con las líneas dadas, igual que la exporta el programa.
func officialSheet(t *testing.T, from, to string, lines ...contabilidad.Line) string {
	t.Helper()

	dir := t.TempDir()
	template := filepath.Join(dir, "plantilla.xlsx")
	sample.WriteAccounting(t, template, legacy.V4SectorCodes())

	statement := contabilidad.Statement{Lines: lines}

	if from != "" {
		first, _ := time.Parse("2006-01-02", from)
		statement.From = first
	}

	if to != "" {
		last, _ := time.Parse("2006-01-02", to)
		statement.To = last
	}

	out := filepath.Join(dir, "hoja.xlsx")
	if err := contabilidad.Write(template, out, statement); err != nil {
		t.Fatal(err)
	}

	return out
}

func monthDB(t *testing.T) *store.Store {
	t.Helper()

	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{File: writeSample(t, "2026-11", 1000), Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestImportarEgresosRegistraSoloLosEgresosYIgnoraLosIngresos(t *testing.T) {
	db := monthDB(t)

	path := officialSheet(t, "2026-11-01", "2026-11-30",
		contabilidad.Line{Code: "I-100", Reference: "-", VES: ratText("118"), USD: ratText("17.26"), COP: ratText("16797700.87")},
		contabilidad.Line{Code: "I-101", COP: ratText("5714703.07")},
		contabilidad.Line{Code: "I-103", USD: ratText("340.8")},
		contabilidad.Line{Code: "E-121", Reference: "47460", COP: ratText("448000")},
		contabilidad.Line{Code: "E-123", Reference: "TRANSF-9", USD: ratText("1398"), VES: ratText("10.5")},
	)

	result, err := ImportPostings(db, "2026-11", path)
	if err != nil || result.Count != 2 || len(result.Problems) != 0 {
		t.Fatalf("debían registrarse 2 egresos: %+v %v", result, err)
	}

	if result.IgnoredIncome != 2 {
		t.Errorf("debían ignorarse 2 cuentas de ingreso (la apertura no cuenta): %d", result.IgnoredIncome)
	}

	postings, err := db.Postings("2026-11")
	if err != nil || len(postings) != 2 {
		t.Fatalf("debían quedar 2 asientos: %d %v", len(postings), err)
	}

	first, second := postings[0], postings[1]
	if first.Code != "E-121" || first.Date != "2026-11-30" || first.Reference != "47460" || first.Concept != "" || first.Amount.COP.FloatString(2) != "448000.00" || first.Amount.VES.Sign() != 0 {
		t.Errorf("primer egreso: %+v", first)
	}

	if second.Code != "E-123" || second.Amount.USD.FloatString(2) != "1398.00" || second.Amount.VES.FloatString(2) != "10.50" || second.Amount.COP.Sign() != 0 {
		t.Errorf("segundo egreso: %+v", second)
	}
}

func TestImportarEgresosUsaElUltimoDiaDelMesSiLaHojaNoTraeFechas(t *testing.T) {
	db := monthDB(t)

	result, err := ImportPostings(db, "2026-11", officialSheet(t, "", "", contabilidad.Line{Code: "E-121", COP: ratText("1000")}))
	if err != nil || result.Count != 1 {
		t.Fatalf("debía registrarse 1 egreso: %+v %v", result, err)
	}

	if postings, _ := db.Postings("2026-11"); len(postings) != 1 || postings[0].Date != "2026-11-30" {
		t.Errorf("sin fechas debía asentarse el último día del mes: %+v", postings)
	}
}

func TestImportarEgresosConErroresNoGuardaNadaYDiceLaCuenta(t *testing.T) {
	db := monthDB(t)

	path := officialSheet(t, "2026-11-01", "2026-11-30",
		contabilidad.Line{Code: "E-121", COP: ratText("100")},
		contabilidad.Line{Code: "E-122", COP: ratText("-5")},
		contabilidad.Line{Code: "E-123", USD: ratText("1.234")},
	)

	result, err := ImportPostings(db, "2026-11", path)
	if err != nil || result.Count != 0 {
		t.Fatalf("con errores no debía registrarse nada: %+v %v", result, err)
	}

	joined := strings.Join(result.Problems, "\n")
	for _, want := range []string{"E-122:", "E-123:", "negativos", "más de dos decimales"} {
		if !strings.Contains(joined, want) {
			t.Errorf("faltó %q en los problemas:\n%s", want, joined)
		}
	}

	if strings.Contains(joined, "E-121:") {
		t.Error("E-121 estaba bien y no debía salir como problema")
	}

	if postings, _ := db.Postings("2026-11"); len(postings) != 0 {
		t.Errorf("no debía quedar ningún asiento guardado: %d", len(postings))
	}
}

func TestImportarEgresosRechazaLoQueNoEsLaHojaDelMes(t *testing.T) {
	db := monthDB(t)

	// La plantilla de reportes no es la hoja de contabilidad.
	if _, err := ImportPostings(db, "2026-11", writeSample(t, "2026-11", 1000)); err == nil {
		t.Error("un archivo de otra plantilla debía rechazarse")
	}

	if _, err := ImportPostings(db, "2026-11", filepath.Join(t.TempDir(), "no-existe.xlsx")); err == nil {
		t.Error("un archivo inexistente debía rechazarse")
	}

	egreso := contabilidad.Line{Code: "E-121", COP: ratText("100")}

	if _, err := ImportPostings(db, "no-es-mes", officialSheet(t, "2026-11-01", "2026-11-30", egreso)); err == nil {
		t.Error("un mes inválido debía rechazarse")
	}

	// Una hoja de otro mes que el elegido se rechaza, con los dos meses en el mensaje.
	_, err := ImportPostings(db, "2026-11", officialSheet(t, "2026-12-01", "2026-12-31", egreso))
	if err == nil || !strings.Contains(err.Error(), "diciembre de 2026") || !strings.Contains(err.Error(), "noviembre de 2026") {
		t.Errorf("una hoja de otro mes debía rechazarse nombrando los dos meses: %v", err)
	}

	// Sin egresos (solo ingresos) no hay nada que registrar.
	if _, err := ImportPostings(db, "2026-11", officialSheet(t, "2026-11-01", "2026-11-30", contabilidad.Line{Code: "I-101", COP: ratText("100")})); err == nil {
		t.Error("una hoja sin egresos debía avisar que no trae ninguno")
	}

	// Un mes que no existe en la base.
	if result, err := ImportPostings(db, "2027-05", officialSheet(t, "2027-05-01", "2027-05-31", egreso)); err != nil || len(result.Problems) == 0 {
		t.Errorf("un mes inexistente debía dar un problema claro: %+v %v", result, err)
	}
}

func TestLaHojaOficialSeLeeIgualQueSeEscribe(t *testing.T) {
	path := officialSheet(t, "2026-11-01", "2026-11-30", contabilidad.Line{Code: "E-134", Reference: "2 RECIBOS", COP: ratText("250000")})

	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}

	read, err := contabilidad.Read(path)
	if err != nil || len(read.Lines) != 1 || read.Lines[0].Code != "E-134" || read.Lines[0].COP.Cmp(ratText("250000")) != 0 {
		t.Errorf("la hoja debía leerse igual que se escribió: %+v %v", read, err)
	}
}

func TestTodasLasCuentasDeLaHojaOficialTienenNombre(t *testing.T) {
	for _, code := range legacy.V4SectorCodes() {
		if name := AccountName(code); strings.HasPrefix(name, "Cuenta ") || strings.HasPrefix(name, "Egreso ") {
			t.Errorf("la cuenta %s no tiene nombre: %q", code, name)
		}
	}
}
