package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

func openedMonth(t *testing.T) *Store {
	t.Helper()

	db := loaded(t)
	if err := db.SetOpening("2026-11", bal("118", "17.26", "1000")); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestCerrarElMesGuardaElSaldoYBloqueaTodoCambio(t *testing.T) {
	db := openedMonth(t)

	id, err := post(db, "2026-11", "E-137", "F-1", bal("0", "0", "100"))
	if err != nil {
		t.Fatal(err)
	}

	exchange, err := db.RecordExchange(Exchange{Month: "2026-11", FromCurrency: "cop", From: rat("500"), ToCurrency: "usd", To: rat("1")})
	if err != nil {
		t.Fatal(err)
	}

	open, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	closure, err := db.CloseMonth("2026-11")
	if err != nil || closure == nil {
		t.Fatalf("el mes debía cerrarse: %v", err)
	}

	if closure.Closing.USD.Cmp(open.Closing.USD) != 0 || closure.Closing.COP.Cmp(open.Closing.COP) != 0 || closure.ClosedAt.IsZero() {
		t.Errorf("el cierre debía guardar el saldo del mes: %+v", closure)
	}

	if _, err := db.CloseMonth("2026-11"); !errors.Is(err, ErrMonthClosed) {
		t.Errorf("cerrar dos veces debía fallar: %v", err)
	}

	// Cada camino de escritura rechaza el cambio con el mismo error y no toca nada.
	attempts := map[string]error{
		"asiento":  func() error { _, e := post(db, "2026-11", "E-137", "F-2", bal("0", "0", "1")); return e }(),
		"anular":   db.Unpost(id),
		"apertura": db.SetOpening("2026-11", bal("1", "1", "1")),
		"cambio": func() error {
			_, e := db.RecordExchange(Exchange{Month: "2026-11", FromCurrency: "cop", From: rat("1"), ToCurrency: "usd", To: rat("1")})
			return e
		}(),
		"anular cambio": db.DeleteExchange(exchange),
		"convención":    db.SetConvention("2026-11", engine.LevelRegion),
		"reporte":       db.ImportPlantilla(readSample(t), settings()),
	}

	for name, err := range attempts {
		if !errors.Is(err, ErrMonthClosed) {
			t.Errorf("%s en un mes cerrado debía fallar con ErrMonthClosed: %v", name, err)
		}
	}

	// Y aunque alguien escriba directo en la base, los disparadores lo impiden.
	for name, statement := range map[string]string{
		"insertar": "INSERT INTO postings(month, code, concept, reference, ves, usd, cop) VALUES ('2026-11', 'E-137', '', '', '0', '0', '1')",
		"borrar":   "DELETE FROM exchanges WHERE month = '2026-11'",
		"cambiar":  "UPDATE openings SET ves = '9' WHERE month = '2026-11'",
		"entradas": "DELETE FROM entries WHERE month = '2026-11'",
		"mes":      "UPDATE months SET usd = '1' WHERE month = '2026-11'",
	} {
		if _, err := db.db.Exec(statement); err == nil || !strings.Contains(err.Error(), "el mes está cerrado") {
			t.Errorf("%s directo en la base debía rechazarlo un disparador: %v", name, err)
		}
	}

	after, err := db.Statement("2026-11")
	if err != nil || after.Closing.COP.Cmp(open.Closing.COP) != 0 {
		t.Errorf("nada de eso debía cambiar el saldo: %v", err)
	}

	if closed, _ := db.ClosedMonths(); !closed["2026-11"] {
		t.Error("ClosedMonths debía listar el mes")
	}
}

func TestReabrirPermiteCorregirYVolverACerrar(t *testing.T) {
	db := openedMonth(t)

	if err := db.ReopenMonth("2026-11"); err == nil {
		t.Error("reabrir un mes abierto debía fallar")
	}

	if _, err := db.CloseMonth("2026-11"); err != nil {
		t.Fatal(err)
	}

	if err := db.ReopenMonth("2026-11"); err != nil {
		t.Fatal(err)
	}

	if closure, err := db.Closure("2026-11"); err != nil || closure != nil {
		t.Fatalf("el mes debía quedar abierto: %+v %v", closure, err)
	}

	if _, err := post(db, "2026-11", "E-137", "F-3", bal("0", "0", "10")); err != nil {
		t.Errorf("reabierto, el mes debía admitir asientos: %v", err)
	}

	if closure, err := db.CloseMonth("2026-11"); err != nil || closure == nil {
		t.Errorf("debía poder cerrarse de nuevo: %v", err)
	}
}

func TestNoSeCierraConSaldoNegativoNiSinApertura(t *testing.T) {
	db := loaded(t)

	if _, err := db.CloseMonth("2026-11"); !errors.Is(err, ErrNoOpening) {
		t.Errorf("sin apertura no se cierra: %v", err)
	}

	if err := db.SetOpening("2026-11", bal("0", "0", "0")); err != nil {
		t.Fatal(err)
	}

	// En la muestra entran 2 USD; un egreso de 5 USD deja el dólar en negativo.
	if _, err := post(db, "2026-11", "E-137", "F-1", bal("0", "5", "0")); err != nil {
		t.Fatal(err)
	}

	_, err := db.CloseMonth("2026-11")
	if !errors.Is(err, ErrNegativeClosing) || !strings.Contains(err.Error(), "dólares") {
		t.Errorf("con el dólar negativo no se cierra y lo dice: %v", err)
	}

	if closure, _ := db.Closure("2026-11"); closure != nil {
		t.Error("el cierre rechazado no debía quedar guardado")
	}

	if _, err := db.CloseMonth("2027-05"); !errors.Is(err, ErrNoMonth) {
		t.Errorf("un mes inexistente no se cierra: %v", err)
	}
}
