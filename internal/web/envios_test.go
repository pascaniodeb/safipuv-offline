package web

import (
	"html"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func TestEnviosMuestraLaDeudaPorMonedaDeOrigenYLasFormasDePago(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/meses/2026-11/envios"))
	for _, want := range []string{
		"Envíos de noviembre de 2026", "Distrito", "Región", "Nacional", "E-121", "E-122", "E-123",
		"Debe", "Ya aplicado", "Pendiente", "Pagar todo lo pendiente", "La misma moneda en que se recibió", "Todo en dólares",
		"Pagar una parte o repartir entre monedas", `name="aplicar1"`, `name="de6"`, `name="en3"`, "Incluye deducción especial",
		`action="/meses/2026-11/envios/distrito/revisar"`, "Bs por dólar",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("Envíos debía contener %q", want)
		}
	}

	if len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatal("ver Envíos no debía crear asientos")
	}
}

func TestPagarTodoUnDestinoPasaPorRevisionYConfirmacion(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	path := "/meses/2026-11/envios/distrito"
	csrf := csrfOf(t, client, ts, "/meses/2026-11/envios")

	// Sin CSRF y con origen ajeno: rechazo, nada escrito.
	for name, resp := range map[string]*http.Response{
		"sin CSRF":     postForm(t, client, ts, path+"/revisar", ts.URL, map[string]string{"modo": "todo", "en": "origen"}),
		"origen ajeno": postForm(t, client, ts, path+"/revisar", "http://otro.example", map[string]string{"csrf": csrf, "modo": "todo", "en": "origen"}),
	} {
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s debía ser 403: %d", name, resp.StatusCode)
		}
	}

	// La revisión muestra las conversiones y no guarda nada.
	resp := postForm(t, client, ts, path+"/revisar", ts.URL, map[string]string{"csrf": csrf, "modo": "todo", "en": "origen", "fecha": "2026-11-20", "referencia": "COMP-9"})
	review := body(t, resp)

	for _, want := range []string{"Confirmar pago a Distrito", "Se salda de la deuda", "El asiento E-121 llevará", "Quedará pendiente", "Confirmar y asentar", `name="confirmar" value="si"`, `name="aplicar1"`, `value="2026-11-20"`, `value="COMP-9"`} {
		if !strings.Contains(review, want) {
			t.Errorf("la revisión debía contener %q", want)
		}
	}

	if len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatal("revisar no debía crear asientos")
	}

	// Sin confirmación explícita, el servidor no escribe aunque lleguen los renglones.
	view, err := app.Deductions(db, "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	district, _ := view.Destination(engine.LevelDistrict)
	form := map[string]string{"csrf": csrf, "fecha": "2026-11-20", "referencia": "COMP-9"}
	n := 0

	for _, request := range app.PayAllRequests(district, "") {
		n++
		form["aplicar"+string(rune('0'+n))] = inputVE(request.Applied)
		form["de"+string(rune('0'+n))] = request.AppliedCurrency
		form["en"+string(rune('0'+n))] = request.PaidCurrency
	}

	resp = postForm(t, client, ts, path+"/pagar", ts.URL, form)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatalf("sin confirmar no debía escribir: %d", resp.StatusCode)
	}

	// Confirmado: un asiento E-121 en las monedas de origen y el destino queda saldado.
	form["confirmar"] = "si"
	resp = postForm(t, client, ts, path+"/pagar", ts.URL, form)
	_ = resp.Body.Close()

	postings := mustPostings(t, db, "2026-11")
	if resp.StatusCode != http.StatusSeeOther || len(postings) != 1 || postings[0].Code != "E-121" || postings[0].Date != "2026-11-20" || postings[0].Reference != "COMP-9" {
		t.Fatalf("debía quedar un asiento E-121: %d %+v", resp.StatusCode, postings)
	}

	after, _ := app.Deductions(db, "2026-11")
	if paid, _ := after.Destination(engine.LevelDistrict); paid.Pending.VES.Sign() != 0 || paid.Pending.USD.Sign() != 0 || paid.Pending.COP.Sign() != 0 {
		t.Errorf("el distrito debía quedar saldado: %+v", paid.Pending)
	}

	if page := body(t, get(t, client, ts.URL+"/meses/2026-11/envios")); !strings.Contains(page, "Pago registrado") || !strings.Contains(page, "saldado en todas sus monedas") {
		t.Errorf("debía avisar el pago y el saldo:\n%s", page)
	}

	// El reenvío no duplica: lo pendiente ya es cero.
	resp = postForm(t, client, ts, path+"/pagar", ts.URL, form)
	_ = resp.Body.Close()

	if got := len(mustPostings(t, db, "2026-11")); got != 1 {
		t.Errorf("el reenvío no debía duplicar el asiento: %d", got)
	}
}

func TestPagarUnaPorcionEnOtraMonedaDesdeLaPantalla(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	view, err := app.Deductions(db, "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	region, _ := view.Destination(engine.LevelRegion)

	// La mitad (a centavos) de lo que se deba en pesos o, si no, en bolívares, pagada en la otra moneda.
	from, to, pending := "cop", "ves", region.Pending.COP
	if pending.Sign() == 0 {
		from, to, pending = "ves", "cop", region.Pending.VES
	}

	half := new(big.Rat).Quo(pending, big.NewRat(2, 1))
	half = engineRound(half)

	csrf := csrfOf(t, client, ts, "/meses/2026-11/envios")
	form := map[string]string{"csrf": csrf, "modo": "partes", "aplicar1": inputVE(half), "de1": from, "en1": to}

	expected, err := view.Convert(engine.LevelRegion, []app.PaymentRequest{{AppliedCurrency: from, Applied: half, PaidCurrency: to}})
	if err != nil {
		t.Fatal(err)
	}

	review := body(t, postForm(t, client, ts, "/meses/2026-11/envios/region/revisar", ts.URL, form))
	if !strings.Contains(review, "Confirmar pago a Región") || !strings.Contains(review, engine.FormatVE(expected[0].Paid)) {
		t.Errorf("la revisión debía mostrar lo que se paga convertido (%s):\n%s", engine.FormatVE(expected[0].Paid), review)
	}

	form["confirmar"] = "si"
	resp := postForm(t, client, ts, "/meses/2026-11/envios/region/pagar", ts.URL, form)
	_ = resp.Body.Close()

	postings := mustPostings(t, db, "2026-11")
	if len(postings) != 1 || postings[0].Code != "E-122" {
		t.Fatalf("debía quedar un asiento E-122: %+v", postings)
	}

	// El asiento lleva solo la moneda en que se pagó, y la deuda de origen baja solo lo aplicado.
	paid := postings[0].Amount.COP
	if to == "ves" {
		paid = postings[0].Amount.VES
	}

	if paid.Cmp(expected[0].Paid) != 0 {
		t.Errorf("el asiento debía llevar %s y lleva %s", expected[0].Paid.FloatString(2), paid.FloatString(2))
	}

	after, _ := app.Deductions(db, "2026-11")
	moved, _ := after.Destination(engine.LevelRegion)

	remaining := moved.Pending.COP
	if from == "ves" {
		remaining = moved.Pending.VES
	}

	if want := new(big.Rat).Sub(pending, half); remaining.Cmp(want) != 0 {
		t.Errorf("la deuda de origen debía quedar en %s y quedó en %s", want.FloatString(2), remaining.FloatString(2))
	}
}

func TestEnviosDeUnMesDelLibroNoSePagaYUnDestinoDesconocidoNoExiste(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	if page := body(t, get(t, client, ts.URL+"/meses/2026-10/envios")); !strings.Contains(page, "Mes de historial") || strings.Contains(page, "Revisar pago") {
		t.Errorf("un mes del libro no admite pagos:\n%s", page)
	}

	csrf := csrfOf(t, client, ts, "/meses/2026-11/envios")

	resp := postForm(t, client, ts, "/meses/2026-10/envios/distrito/pagar", ts.URL, map[string]string{"csrf": csrf, "confirmar": "si", "aplicar1": "1,00", "de1": "ves"})
	_ = resp.Body.Close()

	if len(mustPostings(t, db, "2026-10")) != 0 {
		t.Error("un mes del libro no debía recibir asientos de pago")
	}

	resp = postForm(t, client, ts, "/meses/2026-11/envios/sector/revisar", ts.URL, map[string]string{"csrf": csrf, "modo": "todo"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("el sector no recibe deducciones: %d", resp.StatusCode)
	}
}

// engineRound redondea al centavo (mitad hacia arriba) para armar montos de prueba.
func engineRound(value *big.Rat) *big.Rat {
	text := engine.Format2(value)
	rounded, _ := new(big.Rat).SetString(text)

	return rounded
}

var _ = store.CurrencyVES

// La confirmación debe poder enviarse tal como la página la entrega: se toman sus campos ocultos y se postean sin tocarlos.
func TestLaConfirmacionSeEnviaTalComoLaEntregaLaPagina(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	csrf := csrfOf(t, client, ts, "/meses/2026-11/envios")
	review := body(t, postForm(t, client, ts, "/meses/2026-11/envios/nacional/revisar", ts.URL, map[string]string{"csrf": csrf, "modo": "todo", "en": "usd", "referencia": "TRANSF-7"}))

	hidden := regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

	form := map[string]string{}
	for _, match := range hidden.FindAllStringSubmatch(review, -1) {
		form[match[1]] = html.UnescapeString(match[2])
	}

	if form["confirmar"] != "si" || form["aplicar1"] == "" || form["referencia"] != "TRANSF-7" {
		t.Fatalf("la confirmación debía traer sus campos ocultos: %v", form)
	}

	resp := postForm(t, client, ts, "/meses/2026-11/envios/nacional/pagar", ts.URL, form)
	_ = resp.Body.Close()

	postings := mustPostings(t, db, "2026-11")
	if resp.StatusCode != http.StatusSeeOther || len(postings) != 1 || postings[0].Code != "E-123" {
		t.Fatalf("lo que entregó la página debía poder confirmarse: %d %+v", resp.StatusCode, postings)
	}

	// «Todo en dólares»: el asiento lleva solo dólares, y la nación queda saldada en todas sus monedas de origen.
	if postings[0].Amount.VES.Sign() != 0 || postings[0].Amount.COP.Sign() != 0 || postings[0].Amount.USD.Sign() == 0 {
		t.Errorf("el asiento debía llevar solo dólares: %+v", postings[0].Amount)
	}

	after, _ := app.Deductions(db, "2026-11")
	if nation, _ := after.Destination(engine.LevelNation); nation.Pending.VES.Sign() != 0 || nation.Pending.USD.Sign() != 0 || nation.Pending.COP.Sign() != 0 {
		t.Errorf("la nación debía quedar saldada: %+v", nation.Pending)
	}
}
