package store

import (
	"errors"
	"math/big"
	"path/filepath"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

func rat(text string) *big.Rat { return engine.MustAmount(text) }

func open(t *testing.T) *Store {
	t.Helper()

	db, err := Open(filepath.Join(t.TempDir(), "datos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	return db
}

func sampleBook() *legacy.Book {
	return &legacy.Book{
		Year: 2026,
		Months: []legacy.MonthConfig{
			{
				Month: "2026-01", USD: "500", COP: "5", ConventionLevel: engine.LevelNation,
				Temporaries: map[engine.Key]engine.Temporary{engine.Temporal3: {Name: "EVANGELISMO SECTORIAL", Level: engine.LevelSector}},
			},
			{Month: "2026-02", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}, // sin tasa
		},
		Entries: []legacy.Entry{
			{Month: "2026-01", Church: "A", Pastor: "UNO", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "ves", Amount: "1000"},
			{Month: "2026-01", Church: "A", Pastor: "UNO", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "usd", Amount: "2"},
			{Month: "2026-01", Church: "B", Pastor: "DOS", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "cop", Amount: "5000"},
			{Month: "2026-01", Church: "B", Pastor: "DOS", Original: "EVANGELISMO SEC.", Key: engine.Temporal3, Currency: "ves", Amount: "50"},
			{Month: "2026-02", Church: "A", Pastor: "UNO", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "usd", Amount: "1"},
		},
		Ledger: []legacy.LedgerRow{
			{Month: "2026-01", Kind: "INGRESO", Code: "I-105", V4Codes: []string{"I-103", "I-104"}, NeedsSplit: true, Description: "X", Reference: "-",
				VES: "0", USD: "0", COP: "1", BalVES: "0", BalUSD: "0", BalCOP: "1"},
		},
	}
}

func TestImportThenReportMatchesTheEngine(t *testing.T) {
	db := open(t)

	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	report, err := db.Report("2026-01")
	if err != nil {
		t.Fatal(err)
	}

	// UNO: 1000 + 2 × 500 = 2000. DOS: 5000 ÷ 5 = 1000 de diezmos y 50 de evangelismo.
	if len(report.Rows) != 2 {
		t.Fatalf("pastores: %d", len(report.Rows))
	}

	for key, want := range map[engine.Key]string{engine.Diezmos: "3000", engine.Temporal3: "50"} {
		if report.Totals[key].Cmp(rat(want)) != 0 {
			t.Errorf("%s: %s y debía ser %s", key, report.Totals[key].FloatString(4), want)
		}
	}

	// Diezmos 3000 → sector 750, distrito 225, región 405, nación 1620; evangelismo 50 → sector.
	for level, want := range map[engine.Level]string{engine.LevelSector: "800", engine.LevelDistrict: "225", engine.LevelRegion: "405", engine.LevelNation: "1620"} {
		if report.ByLevel[level].Cmp(rat(want)) != 0 {
			t.Errorf("%s: %s y debía ser %s", level, report.ByLevel[level].FloatString(4), want)
		}
	}
}

func TestImportIsIdempotentAndAllOrNothing(t *testing.T) {
	db := open(t)

	for i := 0; i < 2; i++ {
		if err := db.ImportBook(sampleBook()); err != nil {
			t.Fatal(err)
		}
	}

	months, err := db.Months()
	if err != nil {
		t.Fatal(err)
	}

	if len(months) != 2 || months[0].Entries != 4 || months[1].Entries != 1 {
		t.Errorf("importar dos veces debía dejar lo mismo: %+v", months)
	}

	if !months[0].HasRate || months[1].HasRate {
		t.Errorf("tasas: %+v", months)
	}

	// Un libro con una línea que viola una restricción no deja nada a medias.
	broken := sampleBook()
	broken.Entries = append(broken.Entries, legacy.Entry{Month: "2026-01", Church: "A", Pastor: "UNO", Original: "X", Key: engine.Diezmos, Currency: "euros", Amount: "1"})

	if err := db.ImportBook(broken); err == nil {
		t.Fatal("una moneda inválida debía hacer fallar la importación")
	}

	after, _ := db.Months()
	if len(after) != 2 || after[0].Entries != 4 {
		t.Errorf("tras el fallo la base debía quedar como estaba: %+v", after)
	}
}

func TestReportWithoutRateOrMonth(t *testing.T) {
	db := open(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	// febrero tiene dólares y no tiene tasa
	if _, err := db.Report("2026-02"); !errors.Is(err, engine.ErrMissingRate) {
		t.Errorf("sin tasa debía fallar con ErrMissingRate: %v", err)
	}

	if _, err := db.Report("2026-09"); !errors.Is(err, ErrNoMonth) {
		t.Errorf("un mes que no está guardado debía fallar con ErrNoMonth: %v", err)
	}
}

func TestMonthsCannotBeOutOfShape(t *testing.T) {
	db := open(t)

	if _, err := db.db.Exec("INSERT INTO months(month) VALUES ('julio')"); err == nil {
		t.Error("un mes que no es AAAA-MM debía rechazarse")
	}

	if _, err := db.db.Exec("INSERT INTO months(month, convention_level) VALUES ('2026-07', 'sector')"); err == nil {
		t.Error("la convención no puede quedarse en el sector")
	}
}

func TestOpenRefusesANewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "futuro.sqlite")

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}

	_ = db.Close()

	if _, err := Open(path); err == nil {
		t.Error("una base de una versión más nueva debía rechazarse")
	}
}
