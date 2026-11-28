package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/contabilidad"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

// post asienta sin fecha ni concepto: el atajo que usan las pruebas de la hoja del mes.
func post(db *Store, month, code, reference string, amount accounting.Balance) (int64, error) {
	return db.PostEntry(Posting{Month: month, Code: code, Reference: reference, Amount: amount})
}

func bal(ves, usd, cop string) accounting.Balance {
	return accounting.NewBalance(rat(ves), rat(usd), rat(cop))
}

func line(result *Result, code string) contabilidad.Line {
	for _, item := range result.Statement.Lines {
		if item.Code == code {
			return item
		}
	}

	return contabilidad.Line{}
}

func loaded(t *testing.T) *Store {
	t.Helper()

	db := open(t)
	if err := db.ImportPlantilla(readSample(t), settings()); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestStatementBuildsIncomesWithV4AccountsAndTheOpening(t *testing.T) {
	db := loaded(t)

	if _, err := db.Statement("2026-11"); !errors.Is(err, ErrNoOpening) {
		t.Fatalf("sin apertura debía fallar con ErrNoOpening: %v", err)
	}

	if err := db.SetOpening("2026-11", bal("118", "17.26", "1000")); err != nil {
		t.Fatal(err)
	}

	result, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	// En la muestra: diezmos de UNO 1000 Bs y 2 USD, y 5000 COP de DOS; Única 300 Bs; convención 40 Bs; casilla 1: 500 COP.
	if got := line(result, "I-101"); got.VES.Cmp(rat("1000")) != 0 || got.USD.Cmp(rat("2")) != 0 || got.COP.Cmp(rat("5000")) != 0 {
		t.Errorf("I-101: %+v", got)
	}

	for code, ves := range map[string]string{"I-105": "300", "I-104": "40"} {
		if got := line(result, code); got.VES == nil || got.VES.Cmp(rat(ves)) != 0 {
			t.Errorf("%s: %+v", code, got)
		}
	}

	if got := line(result, "I-112"); got.COP == nil || got.COP.Cmp(rat("500")) != 0 {
		t.Errorf("las colectas temporales van a I-112: %+v", got)
	}

	if got := line(result, "I-100"); got.VES.Cmp(rat("118")) != 0 {
		t.Errorf("la apertura va en I-100: %+v", got)
	}

	// 118 + 1340 de ingresos en bolívares.
	if result.Closing.VES.Cmp(rat("1458")) != 0 || result.Closing.COP.Cmp(rat("6500")) != 0 {
		t.Errorf("cierre: Bs %s, COP %s", result.Closing.VES.FloatString(2), result.Closing.COP.FloatString(2))
	}

	if result.Statement.From.Day() != 1 || result.Statement.To.Day() != 30 {
		t.Errorf("fechas: %s a %s", result.Statement.From, result.Statement.To)
	}
}

func TestPostingsMoveTheClosingAndAreValidated(t *testing.T) {
	db := loaded(t)
	if err := db.SetOpening("2026-11", bal("0", "0", "10000")); err != nil {
		t.Fatal(err)
	}

	if _, err := post(db, "2026-11", "E-121", "47460", bal("0", "0", "448")); err != nil {
		t.Fatal(err)
	}

	id, err := post(db, "2026-11", "e-137", "2 FACTURAS", bal("0", "0", "52"))
	if err != nil {
		t.Fatal(err)
	}

	result, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	if got := line(result, "E-121"); got.Reference != "47460" || got.COP.Cmp(rat("448")) != 0 {
		t.Errorf("E-121: %+v", got)
	}

	// 10000 + 5000 + 500 de ingresos en pesos, menos 500 de egresos.
	if result.Closing.COP.Cmp(rat("15000")) != 0 {
		t.Errorf("cierre en pesos: %s", result.Closing.COP.FloatString(2))
	}

	if err := db.Unpost(id); err != nil {
		t.Fatal(err)
	}

	if after, _ := db.Statement("2026-11"); line(after, "E-137").COP != nil {
		t.Error("un asiento quitado no debía quedar")
	}

	bad := map[string]struct {
		code   string
		amount accounting.Balance
	}{
		"E-143 no existe en v4":      {"E-143", bal("0", "0", "1")},
		"la apertura no se asienta":  {"I-100", bal("0", "0", "1")},
		"un monto negativo":          {"E-121", bal("0", "0", "-1")},
		"sin ningún monto":           {"E-121", bal("0", "0", "0")},
		"una cuenta que no es de v4": {"X-999", bal("0", "0", "1")},
	}

	for name, c := range bad {
		if _, err := post(db, "2026-11", c.code, "", c.amount); err == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}

	if _, err := post(db, "2026-12", "E-121", "", bal("0", "0", "1")); !errors.Is(err, ErrNoMonth) {
		t.Errorf("un mes que no está guardado debía rechazarse: %v", err)
	}

	if err := db.Unpost(9999); err == nil {
		t.Error("quitar un asiento que no existe debía fallar")
	}
}

func TestNextMonthOpensWithThePreviousClosing(t *testing.T) {
	db := loaded(t)

	december := settings()
	december.Month = "2026-12"

	if err := db.ImportPlantilla(readSample(t), december); err != nil {
		t.Fatal(err)
	}

	if err := db.SetOpening("2026-11", bal("0", "0", "1000")); err != nil {
		t.Fatal(err)
	}

	november, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	next, err := db.Statement("2026-12")
	if err != nil {
		t.Fatal(err)
	}

	if next.Opening.COP.Cmp(november.Closing.COP) != 0 || next.Opening.VES.Cmp(november.Closing.VES) != 0 {
		t.Errorf("diciembre debía abrir con el cierre de noviembre: %s contra %s", next.Opening.COP.FloatString(2), november.Closing.COP.FloatString(2))
	}
}

func TestBookMonthsAreNotRebuiltAndFeedTheNextOpening(t *testing.T) {
	db := open(t)

	book := &legacy.Book{
		Year:   2026,
		Months: []legacy.MonthConfig{{Month: "2026-10", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}},
		Ledger: []legacy.LedgerRow{
			{Month: "2026-10", Kind: "INGRESO", Code: "I-100", V4Codes: []string{"I-100"}, Description: "X", Reference: "-",
				VES: "0", USD: "0", COP: "0", BalVES: "118", BalUSD: "17.26", BalCOP: "8610604.72"},
		},
	}
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Statement("2026-10"); !errors.Is(err, ErrBookMonth) {
		t.Errorf("un mes del libro no se reconstruye: %v", err)
	}

	november := settings()
	november.Month = "2026-11"

	if err := db.ImportPlantilla(readSample(t), november); err != nil {
		t.Fatal(err)
	}

	result, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	// Noviembre abre con el saldo con que el tesorero cerró octubre en su libro.
	if result.Opening.COP.Cmp(rat("8610604.72")) != 0 || result.Opening.USD.Cmp(rat("17.26")) != 0 {
		t.Errorf("apertura: %s COP, %s USD", result.Opening.COP.FloatString(2), result.Opening.USD.FloatString(2))
	}
}

func TestStatementWritesTheOfficialSheet(t *testing.T) {
	db := loaded(t)
	if err := db.SetOpening("2026-11", bal("0", "0", "1000")); err != nil {
		t.Fatal(err)
	}

	if _, err := post(db, "2026-11", "E-123", "EMERGENCIA", bal("0", "10", "0")); err != nil {
		t.Fatal(err)
	}

	result, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	result.Statement.Sector = "TÁCHIRA SUR 1"

	template := filepath.Join(t.TempDir(), "plantilla.xlsx")
	sample.WriteAccounting(t, template, legacy.V4SectorCodes())

	out := filepath.Join(t.TempDir(), "noviembre.xlsx")
	if err := contabilidad.Write(template, out, result.Statement); err != nil {
		t.Fatal(err)
	}

	read, err := contabilidad.Read(out)
	if err != nil {
		t.Fatal(err)
	}

	if len(read.Lines) != len(result.Statement.Lines) || read.Sector != "TÁCHIRA SUR 1" {
		t.Errorf("la hoja escrita debía traer las mismas cuentas: %d contra %d", len(read.Lines), len(result.Statement.Lines))
	}
}
