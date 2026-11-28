package store

import (
	"errors"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

// abisopBook trae dos meses de ABISOP del libro: enero con ingresos en pesos y dólares y un envío, y febrero solo con
// ingresos. Las diezmos y las colectas temporales no deben entrar al fondo.
func abisopBook() *legacy.Book {
	temporaries := map[engine.Key]engine.Temporary{engine.Temporal3: {Name: "EVANGELISMO SECTORIAL", Level: engine.LevelSector}}
	months := []legacy.MonthConfig{
		{Month: "2026-01", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: temporaries},
		{Month: "2026-02", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: temporaries},
	}

	entry := func(month string, key engine.Key, currency, amount string) legacy.Entry {
		return legacy.Entry{Month: month, Church: "A", Pastor: "UNO", Original: string(key), Key: key, Currency: currency, Amount: amount}
	}

	return &legacy.Book{
		Year:   2026,
		Months: months,
		Entries: []legacy.Entry{
			entry("2026-01", engine.Abisop, "cop", "100000"),
			entry("2026-01", engine.Abisop, "usd", "20"),
			entry("2026-01", engine.Diezmos, "cop", "999999"),
			entry("2026-01", engine.Temporal3, "cop", "7777"),
			entry("2026-02", engine.Abisop, "cop", "50000"),
		},
		Ledger: []legacy.LedgerRow{
			{Month: "2026-01", Kind: "EGRESO", Code: "E-125", V4Codes: []string{"E-124"}, Description: "Envío a ABISOP", Reference: "REF 1",
				VES: "0", USD: "5", COP: "60000", BalVES: "0", BalUSD: "0", BalCOP: "0"},
			// Un egreso de otro fondo en el mismo mes: no debe restarse a ABISOP.
			{Month: "2026-01", Kind: "EGRESO", Code: "E-124", V4Codes: []string{"E-126"}, Description: "Gastos de campamento", Reference: "REF 2",
				VES: "0", USD: "0", COP: "11111", BalVES: "0", BalUSD: "0", BalCOP: "0"},
		},
	}
}

func TestFundStatementRunsThroughBookMonthsWithItsOpening(t *testing.T) {
	db := open(t)
	if err := db.ImportBook(abisopBook()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.FundStatement("abisop", "2026-02"); !errors.Is(err, ErrNoFundOpening) {
		t.Fatalf("sin apertura debía dar ErrNoFundOpening: %v", err)
	}

	if err := db.SetFundOpening("abisop", "2026-01", bal("0", "3", "10000")); err != nil {
		t.Fatal(err)
	}

	months, err := db.FundStatement("abisop", "2026-02")
	if err != nil || len(months) != 2 {
		t.Fatalf("meses: %d %v", len(months), err)
	}

	january, february := months[0], months[1]

	// Enero: abre con 10000 COP y 3 USD, entran 100000 COP y 20 USD, sale un envío de 60000 COP y 5 USD.
	if january.Opening.COP.Cmp(rat("10000")) != 0 || january.Received.COP.Cmp(rat("100000")) != 0 || january.Received.USD.Cmp(rat("20")) != 0 ||
		january.Sent.COP.Cmp(rat("60000")) != 0 || january.Sent.USD.Cmp(rat("5")) != 0 ||
		january.Closing.COP.Cmp(rat("50000")) != 0 || january.Closing.USD.Cmp(rat("18")) != 0 {
		t.Errorf("enero: %+v", january)
	}

	// Los diezmos, las colectas temporales y el egreso del campamento no tocan el fondo.
	if january.Received.VES.Sign() != 0 || len(january.Movements) != 1 || january.Movements[0].Concept != "Envío a ABISOP" || january.Movements[0].Reference != "REF 1" {
		t.Errorf("movimientos de enero: %+v", january.Movements)
	}

	// Febrero abre con el cierre de enero.
	if february.Opening.COP.Cmp(january.Closing.COP) != 0 || february.Closing.COP.Cmp(rat("100000")) != 0 || february.Closing.USD.Cmp(rat("18")) != 0 {
		t.Errorf("febrero: %+v", february)
	}
}

func TestFundStatementTakesSentMoneyFromPostingsInNewMonths(t *testing.T) {
	db := loaded(t) // 2026-11: la muestra trae 300 Bs de Única Sectorial

	if err := db.SetFundOpening("unica", "2026-11", bal("1000", "0", "0")); err != nil {
		t.Fatal(err)
	}

	if _, err := db.PostEntry(Posting{Month: "2026-11", Date: "2026-11-20", Code: "E-141", Concept: "Entrega del 50 % de la Única", Reference: "ACTA 1", Amount: bal("100", "0", "0")}); err != nil {
		t.Fatal(err)
	}

	// Un asiento de otra cuenta no sale del fondo.
	if _, err := db.PostEntry(Posting{Month: "2026-11", Code: "E-126", Amount: bal("5", "0", "0")}); err != nil {
		t.Fatal(err)
	}

	months, err := db.FundStatement("unica", "2026-11")
	if err != nil || len(months) != 1 {
		t.Fatalf("meses: %d %v", len(months), err)
	}

	got := months[0]
	if got.Received.VES.Cmp(rat("300")) != 0 || got.Sent.VES.Cmp(rat("100")) != 0 || got.Closing.VES.Cmp(rat("1200")) != 0 {
		t.Errorf("estado: %+v", got)
	}

	if len(got.Movements) != 1 || got.Movements[0].Date != "2026-11-20" || got.Movements[0].Concept != "Entrega del 50 % de la Única" {
		t.Errorf("movimientos: %+v", got.Movements)
	}
}

func TestFundStatementRefusesGapsAndBadRequests(t *testing.T) {
	db := loaded(t)
	if err := db.ImportBook(sampleBook()); err != nil { // meses 2026-01 y 2026-02, además del 2026-11 de la plantilla
		t.Fatal(err)
	}

	if err := db.SetFundOpening("campamento", "2026-01", bal("0", "0", "0")); err != nil {
		t.Fatal(err)
	}

	// Falta marzo: el saldo se saltaría sus movimientos.
	if _, err := db.FundStatement("campamento", "2026-11"); !errors.Is(err, ErrFundGap) {
		t.Errorf("un mes faltante debía dar ErrFundGap: %v", err)
	}

	if _, err := db.FundStatement("campamento", "2025-12"); err == nil {
		t.Error("pedir un mes anterior a la apertura debía rechazarse")
	}

	if _, err := db.FundStatement("pecera", "2026-02"); err == nil {
		t.Error("un fondo desconocido debía rechazarse")
	}

	if _, err := db.FundStatement("campamento", "2026-2"); err == nil {
		t.Error("un mes mal escrito debía rechazarse")
	}

	for name, call := range map[string]error{
		"fondo desconocido": db.SetFundOpening("pecera", "2026-01", bal("0", "0", "0")),
		"mes mal escrito":   db.SetFundOpening("abisop", "enero", bal("0", "0", "0")),
		"saldo negativo":    db.SetFundOpening("abisop", "2026-01", bal("0", "0", "-1")),
	} {
		if call == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
}

func TestSetFundOpeningReplacesTheOpeningAndSurvivesReimportingTheBook(t *testing.T) {
	db := open(t)
	if err := db.ImportBook(abisopBook()); err != nil {
		t.Fatal(err)
	}

	for _, copAmount := range []string{"10000", "20000"} {
		if err := db.SetFundOpening("abisop", "2026-01", bal("0", "0", copAmount)); err != nil {
			t.Fatal(err)
		}
	}

	// El mes de apertura es del libro: reimportarlo reemplaza sus meses y la apertura del fondo no debe estorbar.
	if err := db.ImportBook(abisopBook()); err != nil {
		t.Fatalf("reimportar el libro con un fondo abierto en un mes del libro debía poder: %v", err)
	}

	months, err := db.FundStatement("abisop", "2026-01")
	if err != nil || months[0].Opening.COP.Cmp(rat("20000")) != 0 {
		t.Errorf("la apertura debía ser la última: %+v %v", months, err)
	}
}
