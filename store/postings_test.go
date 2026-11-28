package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPostEntryKeepsDateConceptAndReference(t *testing.T) {
	db := loaded(t)

	if err := db.SetOpening("2026-11", bal("0", "0", "100000")); err != nil {
		t.Fatal(err)
	}

	id, err := db.PostEntry(Posting{Month: "2026-11", Date: "2026-11-05", Code: "e-126", Concept: "  Pago   de   la cocina ", Reference: " 47448 ", Amount: bal("0", "0", "380000")})
	if err != nil {
		t.Fatal(err)
	}

	postings, err := db.Postings("2026-11")
	if err != nil || len(postings) != 1 {
		t.Fatalf("asientos: %d %v", len(postings), err)
	}

	got := postings[0]
	if got.ID != id || got.Date != "2026-11-05" || got.Code != "E-126" || got.Concept != "Pago de la cocina" || got.Reference != "47448" || got.Amount.COP.Cmp(rat("380000")) != 0 {
		t.Errorf("asiento: %+v", got)
	}

	if text := postingText(got.Concept, got.Reference); text != "Pago de la cocina (ref. 47448)" {
		t.Errorf("texto: %q", text)
	}

	// El libro lee el concepto y la referencia juntos.
	result, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	if line := line(result, "E-126"); line.Reference != "Pago de la cocina (ref. 47448)" {
		t.Errorf("la referencia de la hoja: %q", line.Reference)
	}
}

func TestPostEntryTextWithOnlyConceptOrOnlyReference(t *testing.T) {
	for _, c := range []struct{ concept, reference, want string }{
		{"Solo concepto", "", "Solo concepto"},
		{"", "9981", "9981"},
		{"", "", ""},
	} {
		if got := postingText(c.concept, c.reference); got != c.want {
			t.Errorf("%+v: %q y debía ser %q", c, got, c.want)
		}
	}
}

func TestPostEntryRejectsBadDatesAndBookMonths(t *testing.T) {
	db := loaded(t)

	for name, date := range map[string]string{"con otro formato": "05/11/2026", "que no existe": "2026-11-31", "de otro mes": "2026-10-30"} {
		_, err := db.PostEntry(Posting{Month: "2026-11", Date: date, Code: "E-126", Amount: bal("0", "0", "1")})
		if err == nil {
			t.Errorf("una fecha %s debía rechazarse", name)
		}
	}

	if _, err := db.PostEntry(Posting{Month: "2026-11", Date: "2026-12-01", Code: "E-126", Amount: bal("0", "0", "1")}); !errors.Is(err, ErrDateOutsideMonth) {
		t.Errorf("una fecha de otro mes debía dar ErrDateOutsideMonth: %v", err)
	}

	// Un mes del libro no recibe asientos nuevos: su contabilidad se escribió allá.
	book := open(t)
	if err := book.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	if _, err := book.PostEntry(Posting{Month: "2026-01", Code: "E-126", Amount: bal("0", "0", "1")}); !errors.Is(err, ErrBookMonth) {
		t.Errorf("un mes del libro debía dar ErrBookMonth: %v", err)
	}

	if postings, _ := db.Postings("2026-11"); len(postings) != 0 {
		t.Errorf("los rechazos no deben guardar nada: %d", len(postings))
	}
}

func TestOpenMigratesAVersion3DatabaseKeepingItsPostings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vieja.sqlite")

	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}

	for _, statement := range []string{
		"PRAGMA foreign_keys = ON", schemaV1, schemaV2, schemaV3,
		"INSERT INTO months(month, usd, cop, convention_level) VALUES ('2026-11', '500', '5', 'region')",
		"INSERT INTO postings(month, code, reference, ves, usd, cop, created_at) VALUES ('2026-11', 'E-126', 'REF-1', '0', '0', '250', '2026-11-05T00:00:00Z')",
		"PRAGMA user_version = 3",
	} {
		if _, err := old.Exec(statement); err != nil {
			t.Fatalf("%s: %v", strings.Fields(statement)[0], err)
		}
	}

	_ = old.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("una base de la versión 3 debía abrirse y migrar: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	var version int
	if err := db.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("versión %d y debía ser %d: %v", version, SchemaVersion, err)
	}

	postings, err := db.Postings("2026-11")
	if err != nil || len(postings) != 1 {
		t.Fatalf("el asiento viejo debía conservarse: %d %v", len(postings), err)
	}

	if got := postings[0]; got.Reference != "REF-1" || got.Date != "" || got.Concept != "" || got.Amount.COP.Cmp(rat("250")) != 0 {
		t.Errorf("asiento migrado: %+v", got)
	}
}
