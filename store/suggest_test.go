package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

// El mes de la plantilla de muestra (2026-11, USD 500, COP 5, convención a la región) reparte 3000 Bs de diezmos y 40 de
// convención así: distrito 225, región 445 (405 + 40) y nación 1620. En pesos son 1125, 2225 y 8100.
func paid(t *testing.T, items []Suggestion) map[string]string {
	t.Helper()

	got := map[string]string{}

	for _, item := range items {
		got[item.Code+"|"+item.Note] = engine.Format2(item.Paid)
	}

	return got
}

func expectPaid(t *testing.T, items []Suggestion, expected map[string]string) {
	t.Helper()

	got := paid(t, items)
	if len(got) != len(expected) || len(items) != len(expected) {
		t.Fatalf("envíos: %v y debían ser %v", got, expected)
	}

	for key, amount := range expected {
		if got[key] != amount {
			t.Errorf("%s: %s y debía ser %s", key, got[key], amount)
		}
	}
}

func TestSuggestConvertsEachRemittanceToTheChosenCurrency(t *testing.T) {
	db := loaded(t)

	cop, err := db.Suggest("2026-11", "cop")
	if err != nil {
		t.Fatal(err)
	}

	expectPaid(t, cop, map[string]string{"E-121|": "1125.00", "E-122|": "2225.00", "E-123|": "8100.00"})

	usd, err := db.Suggest("2026-11", "USD")
	if err != nil {
		t.Fatal(err)
	}

	expectPaid(t, usd, map[string]string{"E-121|": "0.45", "E-122|": "0.89", "E-123|": "3.24"})

	// Sin moneda, en bolívares.
	ves, err := db.Suggest("2026-11", "")
	if err != nil {
		t.Fatal(err)
	}

	expectPaid(t, ves, map[string]string{"E-121|": "225.00", "E-122|": "445.00", "E-123|": "1620.00"})

	if _, err := db.Suggest("2026-11", "euros"); err == nil {
		t.Error("una moneda desconocida debía rechazarse")
	}

	if _, err := db.Suggest("2030-01", "ves"); !errors.Is(err, ErrNoMonth) {
		t.Errorf("un mes que no está debía dar ErrNoMonth: %v", err)
	}
}

func TestSuggestAppliesTheActiveEmergency(t *testing.T) {
	db := loaded(t)

	if _, err := db.DeclareEmergency(config("2026-11", "2026-11", engine.LevelSector, engine.LevelDistrict, engine.LevelRegion), "Pasivos pendientes de la administración anterior"); err != nil {
		t.Fatal(err)
	}

	items, err := db.Suggest("2026-11", "cop")
	if err != nil {
		t.Fatal(err)
	}

	// En pesos: distrito 1125 - 562.50; región 2225 - 1012.50; nación 8100 y tres renglones de emergencia.
	expectPaid(t, items, map[string]string{
		"E-121|":                           "562.50",
		"E-122|":                           "1212.50",
		"E-123|":                           "8100.00",
		"E-123|" + engine.NoteDistrictPart: "562.50",
		"E-123|" + engine.NoteRegionPart:   "1012.50",
		"E-123|" + engine.NoteSectorPart:   "1875.00",
	})
}

func TestSuggestWithoutTheRateRefusesToConvert(t *testing.T) {
	db := open(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	// 2026-02 trae dólares y ninguna tasa: el reporte mismo no se calcula.
	if _, err := db.Suggest("2026-02", "ves"); !errors.Is(err, engine.ErrMissingRate) {
		t.Errorf("sin tasa debía dar ErrMissingRate: %v", err)
	}
}

func TestPostSuggestionsAssentsEverythingAndNeverTwice(t *testing.T) {
	db := loaded(t)

	if _, err := db.DeclareEmergency(config("2026-11", "2026-11", engine.LevelSector, engine.LevelDistrict, engine.LevelRegion), "Pasivos pendientes de la administración anterior"); err != nil {
		t.Fatal(err)
	}

	if err := db.SetOpening("2026-11", bal("0", "0", "20000")); err != nil {
		t.Fatal(err)
	}

	ids, err := db.PostSuggestions("2026-11", "cop")
	if err != nil {
		t.Fatal(err)
	}

	if len(ids) != 6 {
		t.Fatalf("asientos: %d y debían ser 6", len(ids))
	}

	result, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	if got := line(result, "E-121"); got.COP.Cmp(rat("562.5")) != 0 {
		t.Errorf("E-121: %+v", got)
	}

	if got := line(result, "E-122"); got.COP.Cmp(rat("1212.5")) != 0 {
		t.Errorf("E-122: %+v", got)
	}

	// E-123 suma la deducción normal y la emergencia, y su descripción las nombra por separado.
	nation := line(result, "E-123")
	if nation.COP.Cmp(rat("11550")) != 0 { // 8100 + 562.50 + 1012.50 + 1875
		t.Errorf("E-123: %s pesos", nation.COP.FloatString(2))
	}

	for _, part := range []string{"DEDUCCIÓN NACIONAL", engine.NoteDistrictPart, engine.NoteRegionPart, engine.NoteSectorPart} {
		if !strings.Contains(nation.Reference, part) {
			t.Errorf("la descripción de E-123 debía traer %q: %q", part, nation.Reference)
		}
	}

	// El cierre baja por todo lo enviado: abre con 20000, entran 5500 de la muestra y salen 562.5 + 1212.5 + 11550 = 13325.
	if result.Closing.COP.Cmp(rat("12175")) != 0 {
		t.Errorf("cierre en pesos: %s y debía ser 12175", result.Closing.COP.FloatString(2))
	}

	// Asentar dos veces duplicaría los envíos.
	if _, err := db.PostSuggestions("2026-11", "cop"); !errors.Is(err, ErrAlreadyRemitted) {
		t.Fatalf("asentar otra vez debía dar ErrAlreadyRemitted: %v", err)
	}

	// Quitándolos se puede asentar de nuevo, y los asientos anteriores no quedan a medias.
	for _, id := range ids {
		if err := db.Unpost(id); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := db.PostSuggestions("2026-11", "ves"); err != nil {
		t.Errorf("tras quitarlos debía poder asentarse: %v", err)
	}
}

func TestPostSuggestionsRefusesBookMonthsAndLeavesNothingBehind(t *testing.T) {
	db := open(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.PostSuggestions("2026-01", "ves"); !errors.Is(err, ErrBookMonth) {
		t.Fatalf("un mes del libro no se asienta: %v", err)
	}

	var postings int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM postings").Scan(&postings); err != nil || postings != 0 {
		t.Errorf("el rechazo no debía dejar asientos: %d %v", postings, err)
	}
}
