package main

import (
	"bytes"
	"math/big"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// seed crea una base temporal con el libro dado y devuelve su ruta.
func seed(t *testing.T, book *legacy.Book) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "datos.sqlite")

	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	return path
}

func month(name string, temporaries map[engine.Key]engine.Temporary) legacy.MonthConfig {
	if temporaries == nil {
		temporaries = map[engine.Key]engine.Temporary{}
	}

	return legacy.MonthConfig{Month: name, USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: temporaries}
}

func entry(monthName, church, pastor string, key engine.Key, currency, amount string) legacy.Entry {
	return legacy.Entry{Month: monthName, Church: church, Pastor: pastor, Original: string(key), Key: key, Currency: currency, Amount: amount}
}

func execute(t *testing.T, args ...string) string {
	t.Helper()

	var out bytes.Buffer
	if err := run(args, &out); err != nil {
		t.Fatalf("%s: %v", args[0], err)
	}

	return out.String()
}

func TestPercentTextHasNoExtraZeros(t *testing.T) {
	for _, c := range []struct {
		percent *big.Rat
		want    string
	}{
		{big.NewRat(50, 1), "50"}, {big.NewRat(25, 2), "12.5"}, {big.NewRat(100, 1), "100"}, {big.NewRat(1, 2), "0.5"}, {big.NewRat(10, 1), "10"},
	} {
		if got := app.PercentText(c.percent); got != c.want {
			t.Errorf("%s: %q y debía ser %q", c.percent.RatString(), got, c.want)
		}
	}
}

func TestUnicaShowsTheExactPercentAndLeavesTheCedulaEmptyForBookPastors(t *testing.T) {
	db := seed(t, &legacy.Book{
		Year:    2026,
		Months:  []legacy.MonthConfig{month("2026-01", nil)},
		Entries: []legacy.Entry{entry("2026-01", "BARRANCAS", "UNO", engine.UnicaSectorial, "ves", "1000")},
	})

	sheet := filepath.Join(t.TempDir(), "lista.xlsx")
	out := execute(t, "unica", "-db", db, "-year", "2026", "-percent", "12.5", "-out", sheet)

	// El título no redondea 12,5 a 13: la lista se firma.
	if !strings.Contains(out, "entrega del 12.5 %") || !strings.Contains(out, "125.00 Bs") {
		t.Errorf("salida:\n%s", out)
	}

	file, err := excelize.OpenFile(sheet)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	// El historial del libro no trae cédula: la columna queda vacía, no con el nombre.
	for cell, want := range map[string]string{"A4": "BARRANCAS", "B4": "UNO", "C4": "", "G4": "125.00"} {
		if got, _ := file.GetCellValue("Hoja1", cell); got != want {
			t.Errorf("%s: %q y debía ser %q", cell, got, want)
		}
	}
}

func TestFundWarnsWhenTheBalanceGoesNegative(t *testing.T) {
	db := seed(t, &legacy.Book{
		Year:    2026,
		Months:  []legacy.MonthConfig{month("2026-01", nil)},
		Entries: []legacy.Entry{entry("2026-01", "A", "UNO", engine.Abisop, "cop", "100000")},
		Ledger: []legacy.LedgerRow{{
			Month: "2026-01", Kind: "EGRESO", Code: "E-125", V4Codes: []string{"E-124"}, Description: "Envío a ABISOP", Reference: "R1",
			VES: "0", USD: "5", COP: "0", BalVES: "0", BalUSD: "0", BalCOP: "0",
		}},
	})

	execute(t, "set-fund-opening", "-db", db, "-fund", "abisop", "-month", "2026-01")

	// Entró en pesos y salió en dólares: el fondo no convierte, y el dólar queda debajo de cero.
	out := execute(t, "fund", "-db", db, "-fund", "abisop", "-month", "2026-01")
	if !strings.Contains(out, "(saldo negativo)") || !strings.Contains(out, "ATENCIÓN: el saldo queda negativo en 2026-01") {
		t.Errorf("debía avisar del saldo negativo:\n%s", out)
	}
}

func TestMatrixWarnsWhenASlotHeldDifferentCollectionsAndNamesThem(t *testing.T) {
	temporary := func(name string) map[engine.Key]engine.Temporary {
		return map[engine.Key]engine.Temporary{engine.Temporal3: {Name: name, Level: engine.LevelSector}}
	}

	db := seed(t, &legacy.Book{
		Year: 2026,
		Months: []legacy.MonthConfig{
			month("2026-01", temporary("EVANGELISMO SECTORIAL")),
			month("2026-06", temporary("PLANTA ELÉCTRICA")),
		},
		Entries: []legacy.Entry{
			entry("2026-01", "A", "UNO", engine.Temporal3, "ves", "10"),
			entry("2026-06", "A", "UNO", engine.Temporal3, "ves", "20"),
		},
	})

	out := execute(t, "matrix", "-db", db, "-offering", "temporal_3", "-year", "2026")
	if !strings.Contains(out, "ATENCIÓN") || !strings.Contains(out, "EVANGELISMO SECTORIAL") || !strings.Contains(out, "PLANTA ELÉCTRICA") || !strings.Contains(out, "30.00") {
		t.Errorf("debía avisar y nombrar las dos colectas:\n%s", out)
	}
}
