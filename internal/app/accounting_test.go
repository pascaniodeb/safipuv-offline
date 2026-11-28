package app

import (
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func TestParseVEAmountStrictAndExact(t *testing.T) {
	for input, want := range map[string]string{
		"":           "0.00",
		"0":          "0.00",
		"1234":       "1234.00",
		"1234,5":     "1234.50",
		"1234,56":    "1234.56",
		"1.234,56":   "1234.56",
		"12.345.678": "12345678.00",
	} {
		got, err := ParseVEAmount(input)
		if err != nil {
			t.Errorf("ParseVEAmount(%q): %v", input, err)
			continue
		}
		if text := got.FloatString(2); text != want {
			t.Errorf("ParseVEAmount(%q) = %s; want %s", input, text, want)
		}
	}

	for _, input := range []string{"texto", "-1,00", "+1,00", "1,234", "1.23", "1.234.56", "12.34,56", "1,234.56", "1,234,56"} {
		if _, err := ParseVEAmount(input); err == nil {
			t.Errorf("ParseVEAmount(%q) debía fallar", input)
		}
	}
}

func TestAccountingOperationsShareStoreRules(t *testing.T) {
	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{File: writeSample(t, "2026-11", 1000), Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	opening, err := ParseVEBalance("1.234,56", "2,50", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := SetOpening(db, "2026-11", opening); err != nil {
		t.Fatal(err)
	}

	view, err := Accounting(db, "2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if view.FromBook || view.Opening.VES.Cmp(engine.MustAmount("1234.56")) != 0 || view.Opening.USD.Cmp(engine.MustAmount("2.5")) != 0 {
		t.Fatalf("contabilidad inesperada: %+v", view)
	}

	before, err := db.Postings("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	bad, err := ParseVEBalance("-1,00", "", "")
	if err == nil {
		if _, err = PostEntry(db, store.Posting{Month: "2026-11", Code: "E-121", Amount: bad}); err == nil {
			t.Fatal("un asiento negativo debía fallar")
		}
	}

	after, err := db.Postings("2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("el rechazo cambió los asientos: antes %d, después %d", len(before), len(after))
	}

	amount, err := ParseVEBalance("10,25", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := PostEntry(db, store.Posting{Month: "2026-11", Code: "e-121", Amount: amount})
	if err != nil {
		t.Fatal(err)
	}
	if err := Unpost(db, id); err != nil {
		t.Fatal(err)
	}
	postings, err := db.Postings("2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if len(postings) != 0 {
		t.Fatalf("quedaron %d asientos tras anular", len(postings))
	}
}

func TestAccountingMarksBookMonthsReadOnly(t *testing.T) {
	db := openDB(t)
	book := &legacy.Book{
		Year:   2026,
		Months: []legacy.MonthConfig{{Month: "2026-01", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}},
		Entries: []legacy.Entry{{
			Month: "2026-01", Church: "A", Pastor: "UNO", Original: "DIEZMOS",
			Key: engine.Diezmos, Currency: "ves", Amount: "100",
		}},
	}
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	view, err := Accounting(db, "2026-01")
	if err != nil {
		t.Fatal(err)
	}
	const notice = "Este mes viene del libro: es historial y no recibe asientos nuevos"
	if !view.FromBook || view.Notice != notice || view.Statement != nil {
		t.Fatalf("vista histórica inesperada: %+v", view)
	}

	// An absent month still remains an error; it must not be mistaken for book history.
	if _, err := Accounting(db, "2026-11"); err == nil {
		t.Fatal("un mes inexistente debía fallar")
	}
}

func TestParseCLIBalancePreservesDotDecimalAndAcceptsVEInput(t *testing.T) {
	for input, want := range map[string]string{"1234.56": "1234.56", "1.234,56": "1234.56"} {
		balance, err := ParseCLIBalance(input, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if got := balance.VES.FloatString(2); got != want {
			t.Fatalf("ParseCLIBalance(%q) = %s; want %s", input, got, want)
		}
	}
}
