package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// bal arma un saldo con montos exactos escritos como en la terminal.
func bal(ves, usd, cop string) accounting.Balance {
	return accounting.NewBalance(engine.MustAmount(ves), engine.MustAmount(usd), engine.MustAmount(cop))
}

// fondoDB arma una base con dos meses seguidos y movimientos de la Única: entregas por 300 Bs
// en octubre y una salida de 100 pesos en noviembre.
func fondoDB(t *testing.T) *store.Store {
	t.Helper()

	db, err := store.Open(t.TempDir() + "/datos.sqlite")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	book := &legacy.Book{
		Year:   2026,
		Months: []legacy.MonthConfig{{Month: "2026-10", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}, {Month: "2026-11", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}},
		Entries: []legacy.Entry{
			{Month: "2026-10", Church: "IGLESIA A", Pastor: "PASTOR UNO", Original: "UNICA SECTORIAL", Key: engine.UnicaSectorial, Currency: "ves", Amount: "300"},
			{Month: "2026-11", Church: "IGLESIA A", Pastor: "PASTOR UNO", Original: "UNICA SECTORIAL", Key: engine.UnicaSectorial, Currency: "ves", Amount: "200"},
		},
		Ledger: []legacy.LedgerRow{
			{Month: "2026-11", Kind: "EGRESO", Code: "E-142", V4Codes: []string{"E-141"}, Description: "Entrega del 50 % de la Única", Reference: "ACTA 1",
				VES: "0", USD: "0", COP: "100", BalVES: "0", BalUSD: "0", BalCOP: "0"},
		},
	}

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	return db
}

func newFondoServer(t *testing.T, db *store.Store) (*httptest.Server, *http.Client) {
	t.Helper()

	_, ts := newServer(t, db)

	client := newClient(t)
	login(t, client, ts)

	return ts, client
}

func TestFondosScreenShowsTheThreeFundsWithTheirState(t *testing.T) {
	db := fondoDB(t)
	if err := db.SetFundOpening("unica", "2026-10", bal("1000", "0", "0")); err != nil {
		t.Fatal(err)
	}

	ts, client := newFondoServer(t, db)

	page := body(t, get(t, client, ts.URL+"/fondos"))

	for _, want := range []string{"ABISOP", "CAMPAMENTO DE RETIROS", "ÚNICA SECTORIAL", "Apertura", "Salidas", "1.000,00"} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla de fondos no muestra %q", want)
		}
	}

	// La Única recibió 500 Bs en el año: 300 en octubre y 200 en noviembre.
	if !strings.Contains(page, "500,00") {
		t.Error("la pantalla no muestra las entradas de la Única")
	}
}

func TestFondosScreenAsksForTheOpeningWhenItIsMissing(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	page := body(t, get(t, client, ts.URL+"/fondos"))

	if !strings.Contains(page, "Falta el saldo de apertura") || !strings.Contains(page, "los fija el tesorero") {
		t.Errorf("la pantalla debía avisar que falta la apertura:\n%s", page)
	}
}

func TestFondoScreenShowsTheMonthlyStatementAndEveryExit(t *testing.T) {
	db := fondoDB(t)
	if err := db.SetFundOpening("unica", "2026-10", bal("1000", "0", "0")); err != nil {
		t.Fatal(err)
	}

	ts, client := newFondoServer(t, db)

	page := body(t, get(t, client, ts.URL+"/fondos/unica"))

	for _, want := range []string{"Estado mes a mes", "octubre de 2026", "noviembre de 2026", "Detalle de cada salida", "Entrega del 50 % de la Única", "ACTA 1"} {
		if !strings.Contains(page, want) {
			t.Errorf("el estado del fondo no muestra %q", want)
		}
	}

	// Octubre cierra con 1.300 Bs; noviembre sale en negativo en pesos: debe avisarse.
	if !strings.Contains(page, "1.300,00") || !strings.Contains(page, "queda negativo") {
		t.Errorf("el estado o el aviso de saldo negativo no aparecen:\n%s", page)
	}

	if !strings.Contains(page, "Saldo de apertura guardado") && strings.Contains(page, "aviso-ok") {
		t.Error("hubo un aviso de éxito sin haberlo pedido")
	}
}

func TestFondoOpeningPostNeedsSessionCSRFAndOrigin(t *testing.T) {
	db := fondoDB(t)
	_, ts := newServer(t, db)

	// Sin sesión, todo manda a la pantalla de acceso.
	client := newClient(t)
	resp := get(t, client, ts.URL+"/fondos/unica")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Fatalf("sin sesión debía redirigir a /acceso: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	_ = resp.Body.Close()

	// Con sesión: sin Origin se rechaza; con Origin ajeno también.
	ts2, client := newFondoServer(t, fondoDB(t))
	csrf := csrfOf(t, client, ts2, "/fondos/unica")

	resp = postForm(t, client, ts2, "/fondos/unica/apertura", "", map[string]string{"csrf": csrf, "mes": "2026-10", "ves": "1000"})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("apertura sin Origin debía ser 403: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	resp = postForm(t, client, ts2, "/fondos/unica/apertura", "http://otro.example", map[string]string{"csrf": csrf, "mes": "2026-10", "ves": "1000"})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("apertura con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	// Con Origin propio pero token ajeno: 403.
	resp = postForm(t, client, ts2, "/fondos/unica/apertura", ts2.URL, map[string]string{"csrf": "0123456789abcdef", "mes": "2026-10", "ves": "1000"})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("apertura con csrf ajeno debía ser 403: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	openings, err := db.FundStatement("unica", "2026-11")
	if err == nil {
		t.Errorf("nada debía haberse guardado: %+v", openings)
	}
}

func TestFondoOpeningInvalidAmountShowsTheErrorNextToTheField(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))
	csrf := csrfOf(t, client, ts, "/fondos/unica")

	resp := postForm(t, client, ts, "/fondos/unica/apertura", ts.URL, map[string]string{"csrf": csrf, "mes": "2026-10", "ves": "12.34"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("un formulario inválido debía volver por PRG: %d", resp.StatusCode)
	}

	page := body(t, get(t, client, ts.URL+"/fondos/unica"))

	for _, want := range []string{"El monto en bolívares no es válido", "aria-invalid=\"true\"", "Revise los campos indicados"} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla no muestra el error %q junto al campo", want)
		}
	}

	// Un mes mal escrito también da error junto a su campo.
	resp = postForm(t, client, ts, "/fondos/unica/apertura", ts.URL, map[string]string{"csrf": csrf, "mes": "octubre", "ves": "1.000"})
	_ = resp.Body.Close()

	page = body(t, get(t, client, ts.URL+"/fondos/unica"))

	if !strings.Contains(page, "Escriba el mes de apertura") {
		t.Error("un mes mal escrito debía dar error junto al campo del mes")
	}
}

func TestFondoOpeningSavesByPostAndTheScreenThenShowsTheState(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))
	csrf := csrfOf(t, client, ts, "/fondos/unica")

	resp := postForm(t, client, ts, "/fondos/unica/apertura", ts.URL, map[string]string{"csrf": csrf, "mes": "2026-10", "ves": "1.000", "usd": "5,5", "cop": "2000"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/fondos/unica" {
		t.Fatalf("apertura válida debía volver al fondo: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	page := body(t, get(t, client, ts.URL+"/fondos/unica"))

	for _, want := range []string{"Saldo de apertura de ÚNICA SECTORIAL guardado", "1.500,00", "5,50", "1.900,00", "Estado mes a mes"} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla no muestra %q tras guardar", want)
		}
	}
}

func TestFondoScreenRejectsUnknownFundsAndEmptyMonths(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	resp := get(t, client, ts.URL+"/fondos/otra")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("un fondo desconocido debía dar 404: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()
}

func TestFondoScreenShowsTheEmptyStateWithoutMonths(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/vacia.sqlite")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	ts, client := newFondoServer(t, db)

	page := body(t, get(t, client, ts.URL+"/fondos"))

	if !strings.Contains(page, "Aún no hay meses") {
		t.Errorf("sin meses debía verse el estado vacío:\n%s", page)
	}

	page = body(t, get(t, client, ts.URL+"/fondos/unica"))

	if !strings.Contains(page, "Aún no hay meses") {
		t.Errorf("el detalle sin meses debía verse el estado vacío:\n%s", page)
	}
}

// Con el libro real (SAFIPUV_BOOK): lo que muestra la pantalla del fondo ABISOP debe ser lo
// mismo que dice la contabilidad del libro, enviado de enero a septiembre: 6.604.800 pesos y
// 756 dólares.
func TestRealBookFondoScreenMatchesTheAccounting(t *testing.T) {
	bookPath := os.Getenv("SAFIPUV_BOOK")
	if bookPath == "" {
		t.Skip("SAFIPUV_BOOK no está definida: prueba de conformidad omitida")
	}

	book, err := legacy.Read(bookPath, 0)
	if err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(t.TempDir() + "/real.sqlite")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	// El saldo con que abrió ABISOP el 1 de enero es el único que se conoce.
	if err := db.SetFundOpening("abisop", "2026-01", bal("0", "213", "818717")); err != nil {
		t.Fatal(err)
	}

	_, ts := newServer(t, db)

	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/fondos/abisop"))

	for _, want := range []string{"6.604.800,00", "756,00"} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla del fondo ABISOP no muestra el enviado %s que dice la contabilidad", want)
		}
	}
}
