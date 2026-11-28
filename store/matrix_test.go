package store

import (
	"math/big"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

// mixed trae enero y febrero del libro (sin cédulas) y noviembre de la plantilla (con cédulas): los mismos dos
// pastores, UNO de la iglesia A y DOS de la B.
func mixed(t *testing.T) *Store {
	t.Helper()

	db := loaded(t)
	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestOfferingMatrixJoinsThePastorAcrossBookAndPlantilla(t *testing.T) {
	matrix, err := mixed(t).OfferingMatrix(engine.Diezmos, 2026)
	if err != nil {
		t.Fatal(err)
	}

	if len(matrix.Months) != 12 || matrix.Months[0] != "2026-01" || matrix.Months[11] != "2026-12" {
		t.Fatalf("meses: %v", matrix.Months)
	}

	// Dos pastores, no cuatro: enero (libro) y noviembre (plantilla) son las mismas personas.
	if len(matrix.Rows) != 2 {
		t.Fatalf("filas: %d: %+v", len(matrix.Rows), matrix.Rows)
	}

	uno, dos := matrix.Rows[0], matrix.Rows[1]
	if uno.Church != "A" || uno.Pastor != "UNO" || uno.ID != "100" || dos.Church != "B" || dos.ID != "200" {
		t.Errorf("identidades: %+v %+v", uno, dos)
	}

	// UNO: enero 1000 Bs y 2 USD (libro), febrero 1 USD (libro), noviembre 1000 Bs y 2 USD (plantilla).
	if uno.ByMonth["2026-01"].VES.Cmp(rat("1000")) != 0 || uno.ByMonth["2026-02"].USD.Cmp(rat("1")) != 0 || uno.ByMonth["2026-11"].VES.Cmp(rat("1000")) != 0 {
		t.Errorf("meses de UNO: %+v", uno.ByMonth)
	}

	if uno.Total.VES.Cmp(rat("2000")) != 0 || uno.Total.USD.Cmp(rat("5")) != 0 || uno.Total.COP.Sign() != 0 {
		t.Errorf("total de UNO: %+v", uno.Total)
	}

	// DOS: 5000 pesos en enero y 5000 en noviembre.
	if dos.Total.COP.Cmp(rat("10000")) != 0 {
		t.Errorf("total de DOS: %+v", dos.Total)
	}

	// Los totales del año suman a los dos pastores, mes por mes.
	if matrix.Total.COP.Cmp(rat("10000")) != 0 || matrix.Total.VES.Cmp(rat("2000")) != 0 || matrix.Totals["2026-01"].COP.Cmp(rat("5000")) != 0 {
		t.Errorf("totales: %+v %+v", matrix.Total, matrix.Totals["2026-01"])
	}
}

func TestOfferingMatrixOnlyListsWhoGaveAndOnlyThatYear(t *testing.T) {
	db := mixed(t)

	// Nadie entregó Sede Nacional en 2026.
	matrix, err := db.OfferingMatrix(engine.SedeNacional, 2026)
	if err != nil || len(matrix.Rows) != 0 || matrix.Total.VES.Sign() != 0 {
		t.Errorf("sin entregas: %d filas %v", len(matrix.Rows), err)
	}

	// Otro año no ve los meses de 2026.
	other, err := db.OfferingMatrix(engine.Diezmos, 2025)
	if err != nil || len(other.Rows) != 0 {
		t.Errorf("2025: %d filas %v", len(other.Rows), err)
	}

	for _, bad := range []engine.Key{"diezmo", "temporal_0", ""} {
		if _, err := db.OfferingMatrix(bad, 2026); err == nil {
			t.Errorf("la ofrenda %q debía rechazarse", bad)
		}
	}

	if _, err := db.OfferingMatrix(engine.Diezmos, 1999); err == nil {
		t.Error("un año fuera de rango debía rechazarse")
	}
}

func TestUnicaPayoutIsHalfOfWhatEachPastorGave(t *testing.T) {
	// La muestra de la plantilla trae 300 Bs de Única de DOS en noviembre.
	payout, err := loaded(t).UnicaPayout(2026, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(payout.Rows) != 1 || payout.Rows[0].Pastor != "DOS" || payout.Rows[0].Total.VES.Cmp(rat("300")) != 0 || payout.Rows[0].Share.VES.Cmp(rat("150")) != 0 {
		t.Fatalf("lista: %+v", payout.Rows)
	}

	if payout.Percent.Cmp(rat("50")) != 0 || payout.Share.VES.Cmp(rat("150")) != 0 || payout.Total.VES.Cmp(rat("300")) != 0 {
		t.Errorf("totales: %+v", payout)
	}

	for _, bad := range []string{"0", "-5", "101"} {
		if _, err := loaded(t).UnicaPayout(2026, rat(bad)); err == nil {
			t.Errorf("el porcentaje %s debía rechazarse", bad)
		}
	}
}

func TestUnicaPayoutTotalIsTheSumOfTheRoundedRows(t *testing.T) {
	// Dos pastores con 0,05 cada uno: la mitad exacta es 0,025, que a centavos es 0,03. El total que se firma es 0,06, la
	// suma de lo que dice cada fila, no 0,05.
	entry := func(pastor string) legacy.Entry {
		return legacy.Entry{Month: "2026-01", Church: pastor, Pastor: pastor, Original: "UNICA", Key: engine.UnicaSectorial, Currency: "ves", Amount: "0.05"}
	}

	db := open(t)
	book := &legacy.Book{
		Year:    2026,
		Months:  []legacy.MonthConfig{{Month: "2026-01", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}},
		Entries: []legacy.Entry{entry("UNO"), entry("DOS")},
	}

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	payout, err := db.UnicaPayout(2026, rat("50"))
	if err != nil {
		t.Fatal(err)
	}

	for _, row := range payout.Rows {
		if row.Share.VES.Cmp(rat("0.03")) != 0 {
			t.Errorf("%s: %s y debía ser 0.03", row.Pastor, row.Share.VES.FloatString(4))
		}
	}

	if payout.Share.VES.Cmp(rat("0.06")) != 0 || payout.Total.VES.Cmp(big.NewRat(1, 10)) != 0 {
		t.Errorf("totales: parte %s y total %s", payout.Share.VES.FloatString(4), payout.Total.VES.FloatString(4))
	}
}

func TestOfferingMatrixDoesNotSplitAPastorWhoseChurchLabelChanges(t *testing.T) {
	// El libro lista a un pastor adjunto con la iglesia «PASTOR ADJUNTO» y monto cero, y con la que sirve y lo que entregó.
	entry := func(month, church, amount string) legacy.Entry {
		return legacy.Entry{Month: month, Church: church, Pastor: "ADJUNTO UNO", Original: "UNICA", Key: engine.UnicaSectorial, Currency: "cop", Amount: amount}
	}

	db := open(t)
	book := &legacy.Book{
		Year: 2026,
		Months: []legacy.MonthConfig{
			{Month: "2026-01", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}},
			{Month: "2026-02", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}},
		},
		Entries: []legacy.Entry{
			entry("2026-01", "PASTOR ADJUNTO", "0"),
			entry("2026-01", "PASTOR ADJUNTO CENTRAL", "50000"),
			entry("2026-02", "PASTOR ADJUNTO", "0"),
			entry("2026-02", "PASTOR ADJUNTO CENTRAL", "50000"),
			// Y uno que figura siempre en cero: no entregó nada y no sale.
			{Month: "2026-01", Church: "PASTOR ADJUNTO", Pastor: "SIN ENTREGA", Original: "UNICA", Key: engine.UnicaSectorial, Currency: "cop", Amount: "0"},
		},
	}

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	matrix, err := db.OfferingMatrix(engine.UnicaSectorial, 2026)
	if err != nil || len(matrix.Rows) != 1 {
		t.Fatalf("filas: %d %v", len(matrix.Rows), err)
	}

	row := matrix.Rows[0]
	if row.Pastor != "ADJUNTO UNO" || row.Church != "PASTOR ADJUNTO CENTRAL" || row.Total.COP.Cmp(rat("100000")) != 0 {
		t.Errorf("fila: %+v", row)
	}

	payout, err := db.UnicaPayout(2026, nil)
	if err != nil || len(payout.Rows) != 1 || payout.Rows[0].Share.COP.Cmp(rat("50000")) != 0 {
		t.Errorf("la lista de entrega debía traer un solo renglón de 50000: %+v %v", payout, err)
	}
}

func TestOfferingMatrixKeepsBookRowsApartWhenTwoCedulasShareAName(t *testing.T) {
	// Dos pastores de la plantilla con el mismo nombre y cédulas distintas: el libro no dice cuál es cuál, así que su
	// renglón queda aparte y no se le atribuye a ninguno.
	db := loaded(t)

	if _, err := db.db.Exec(`INSERT INTO entries(month, source, cedula, church, pastor, original, key, currency, amount)
		VALUES ('2026-11', 'plantilla', '999', 'OTRA', 'DOS', 'DIEZMOS', 'diezmos', 'cop', '1000')`); err != nil {
		t.Fatal(err)
	}

	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	matrix, err := db.OfferingMatrix(engine.Diezmos, 2026)
	if err != nil {
		t.Fatal(err)
	}

	ids := map[string]bool{}
	for _, row := range matrix.Rows {
		ids[row.ID] = true
	}

	// UNO (100), los dos DOS (200 y 999) y el DOS del libro, que queda por su nombre.
	if !ids["100"] || !ids["200"] || !ids["999"] || !ids["DOS"] || len(ids) != 4 {
		t.Errorf("identidades: %v", ids)
	}
}
