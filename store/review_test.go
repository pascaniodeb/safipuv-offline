package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

// Pruebas que reproducen lo que encontró la revisión independiente de la fase 4.

func TestAMonthWithBookEntriesButNoLedgerIsStillABookMonth(t *testing.T) {
	// En sampleBook, 2026-02 trae entradas del libro y ninguna fila de contabilidad.
	db := open(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.PostEntry(Posting{Month: "2026-02", Code: "E-121", Amount: bal("0", "0", "1")}); !errors.Is(err, ErrBookMonth) {
		t.Errorf("un asiento en un mes con entradas del libro debía dar ErrBookMonth: %v", err)
	}

	if err := db.SetOpening("2026-02", bal("0", "0", "1")); !errors.Is(err, ErrBookMonth) {
		t.Errorf("una apertura en un mes del libro debía dar ErrBookMonth: %v", err)
	}

	// Y reimportar el libro sigue funcionando.
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Errorf("reimportar el libro: %v", err)
	}
}

func TestImportBookExplainsWhenAMonthAlreadyHasPostings(t *testing.T) {
	// Una base de antes de esta regla pudo guardar un asiento en un mes del libro: la importación debe decirlo.
	db := open(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.db.Exec(`INSERT INTO postings(month, code, reference, ves, usd, cop, created_at)
		VALUES ('2026-02', 'E-121', '', '0', '0', '1', '2026-02-05T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	err := db.ImportBook(sampleBook())
	if err == nil || strings.Contains(err.Error(), "FOREIGN KEY") || !strings.Contains(err.Error(), "2026-02") {
		t.Errorf("debía explicar qué mes tiene asientos, no fallar por la clave foránea: %v", err)
	}
}

func TestFundCountsIncomePostedByHand(t *testing.T) {
	db := loaded(t)

	if err := db.SetFundOpening("abisop", "2026-11", bal("0", "0", "0")); err != nil {
		t.Fatal(err)
	}

	if _, err := db.PostEntry(Posting{Month: "2026-11", Code: "I-109", Concept: "Aporte extraordinario para ABISOP", Amount: bal("100", "0", "0")}); err != nil {
		t.Fatal(err)
	}

	months, err := db.FundStatement("abisop", "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	// La hoja del mes suma ese asiento en I-109: el fondo debe sumarlo igual.
	if got := months[0].Received.VES; got.Cmp(rat("100")) != 0 || months[0].Closing.VES.Cmp(rat("100")) != 0 {
		t.Errorf("el ingreso asentado a mano no entró al fondo: %+v", months[0])
	}

	if err := db.SetOpening("2026-11", bal("0", "0", "0")); err != nil {
		t.Fatal(err)
	}

	sheet, err := db.Statement("2026-11")
	if err != nil || line(sheet, "I-109").VES.Cmp(rat("100")) != 0 {
		t.Fatalf("la hoja debía traer 100 en I-109: %v", err)
	}
}

func TestMatrixKeepsApartTwoPastorsWithTheSameNameGivingInTheSameMonth(t *testing.T) {
	entry := func(church string) legacy.Entry {
		return legacy.Entry{Month: "2026-01", Church: church, Pastor: "JOSE PEREZ", Original: "UNICA", Key: engine.UnicaSectorial, Currency: "ves", Amount: "100"}
	}

	db := open(t)
	book := &legacy.Book{
		Year:    2026,
		Months:  []legacy.MonthConfig{{Month: "2026-01", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}},
		Entries: []legacy.Entry{entry("IGLESIA A"), entry("IGLESIA B")},
	}

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	payout, err := db.UnicaPayout(2026, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Dos personas con renglón y firma cada una, no una sola con 200.
	if len(payout.Rows) != 2 {
		t.Fatalf("renglones: %d: %+v", len(payout.Rows), payout.Rows)
	}

	for _, row := range payout.Rows {
		if row.Total.VES.Cmp(rat("100")) != 0 || row.Share.VES.Cmp(rat("50")) != 0 {
			t.Errorf("renglón: %+v", row)
		}
	}
}

func TestMatrixNormalizesTheCedulaAndExposesItSeparately(t *testing.T) {
	db := loaded(t)

	// La misma cédula escrita de dos maneras es una sola persona.
	for _, cedula := range []string{" v-100 ", "V-100"} {
		if _, err := db.db.Exec(`INSERT INTO entries(month, source, cedula, church, pastor, original, key, currency, amount)
			VALUES ('2026-11', 'plantilla', ?, 'A', 'UNO', 'DIEZMOS', 'poder_uno', 'ves', '10')`, cedula); err != nil {
			t.Fatal(err)
		}
	}

	matrix, err := db.OfferingMatrix(engine.PoderDelUno, 2026)
	if err != nil || len(matrix.Rows) != 1 || matrix.Rows[0].Total.VES.Cmp(rat("20")) != 0 {
		t.Fatalf("la misma cédula con otro formato debía ser una fila: %+v %v", matrix.Rows, err)
	}

	if matrix.Rows[0].Cedula != "V-100" {
		t.Errorf("cédula: %q", matrix.Rows[0].Cedula)
	}

	// Un pastor del libro, sin cédula, no tiene una: no se hace pasar su nombre por una.
	withBook, err := mixed(t).OfferingMatrix(engine.Diezmos, 2026)
	if err != nil {
		t.Fatal(err)
	}

	for _, row := range withBook.Rows {
		if strings.EqualFold(row.Cedula, row.Pastor) {
			t.Errorf("la cédula de %s no puede ser su nombre", row.Pastor)
		}
	}

	onlyBook := open(t)
	if err := onlyBook.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	book, err := onlyBook.OfferingMatrix(engine.Diezmos, 2026)
	if err != nil || len(book.Rows) == 0 || book.Rows[0].Cedula != "" {
		t.Errorf("sin cédula en el libro debía quedar vacía: %+v %v", book.Rows, err)
	}
}

func TestMatrixWarnsWhenATemporarySlotHeldDifferentCollections(t *testing.T) {
	temporary := func(name string) map[engine.Key]engine.Temporary {
		return map[engine.Key]engine.Temporary{engine.Temporal3: {Name: name, Level: engine.LevelSector}}
	}

	entry := func(month string) legacy.Entry {
		return legacy.Entry{Month: month, Church: "A", Pastor: "UNO", Original: "COLECTA", Key: engine.Temporal3, Currency: "ves", Amount: "10"}
	}

	db := open(t)
	book := &legacy.Book{
		Year: 2026,
		Months: []legacy.MonthConfig{
			{Month: "2026-01", ConventionLevel: engine.LevelNation, Temporaries: temporary("EVANGELISMO SECTORIAL")},
			{Month: "2026-02", ConventionLevel: engine.LevelNation, Temporaries: temporary("EVANGELISMO SECTORIAL")},
			{Month: "2026-06", ConventionLevel: engine.LevelNation, Temporaries: temporary("PLANTA ELÉCTRICA")},
		},
		Entries: []legacy.Entry{entry("2026-01"), entry("2026-02"), entry("2026-06")},
	}

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	matrix, err := db.OfferingMatrix(engine.Temporal3, 2026)
	if err != nil {
		t.Fatal(err)
	}

	if len(matrix.Names) != 2 || matrix.Names[0] != "EVANGELISMO SECTORIAL" || matrix.Names[1] != "PLANTA ELÉCTRICA" {
		t.Errorf("nombres de la casilla: %v", matrix.Names)
	}
}

func TestAmountsWithMoreThanCentsAreRejected(t *testing.T) {
	db := loaded(t)

	if _, err := db.PostEntry(Posting{Month: "2026-11", Code: "E-121", Amount: bal("0", "0", "1.234")}); err == nil {
		t.Error("un asiento con tres decimales debía rechazarse")
	}

	if err := db.SetFundOpening("abisop", "2026-11", bal("0", "0", "1.234")); err == nil {
		t.Error("una apertura de fondo con tres decimales debía rechazarse")
	}

	if _, err := db.PostEntry(Posting{Month: "2026-11", Code: "E-121", Amount: bal("0", "0", "1.23")}); err != nil {
		t.Errorf("dos decimales debía aceptarse: %v", err)
	}
}
