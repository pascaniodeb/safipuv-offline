package web

import (
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func TestCambioDeDivisasDesdeLaPantalla(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	if err := db.SetOpening("2026-11", accounting.NewBalance(rat("0"), rat("0"), rat("50000"))); err != nil {
		t.Fatal(err)
	}

	path := "/meses/2026-11/asientos"
	page := body(t, get(t, client, ts.URL+path))

	for _, want := range []string{"Cambio de divisas", `action="/meses/2026-11/cambios"`, `name="entrego_monto"`, `name="recibio_moneda"`, "Registrar el cambio"} {
		if !strings.Contains(page, want) {
			t.Errorf("Asientos debía contener %q", want)
		}
	}

	csrf := csrfOf(t, client, ts, path)
	form := map[string]string{"csrf": csrf, "entrego_monto": "1.000,00", "entrego_moneda": "cop", "recibio_monto": "2,50", "recibio_moneda": "usd", "fecha": "2026-11-12", "descripcion": "compra de dólares"}

	// Sin CSRF y con origen ajeno: rechazo, nada escrito.
	noCSRF := map[string]string{"entrego_monto": "1.000,00", "entrego_moneda": "cop", "recibio_monto": "2,50", "recibio_moneda": "usd"}
	if resp := postEncoded(t, client, ts, "/meses/2026-11/cambios", ts.URL, noCSRF); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	if resp := postEncoded(t, client, ts, "/meses/2026-11/cambios", "http://otro.example", form); resp.StatusCode != http.StatusForbidden {
		t.Errorf("con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	if list, _ := db.Exchanges("2026-11"); len(list) != 0 {
		t.Fatalf("lo rechazado no debía guardarse: %+v", list)
	}

	// Registrar: PRG, queda en la lista y en el resumen de Contabilidad.
	resp := postEncoded(t, client, ts, "/meses/2026-11/cambios", ts.URL, form)
	_ = resp.Body.Close()

	list, _ := db.Exchanges("2026-11")
	if resp.StatusCode != http.StatusSeeOther || len(list) != 1 || list[0].Date != "2026-11-12" {
		t.Fatalf("debía registrarse el cambio: %d %+v", resp.StatusCode, list)
	}

	page = body(t, get(t, client, ts.URL+path))
	if !strings.Contains(page, "Cambio de divisas registrado") || !strings.Contains(page, "COMPRA DE DÓLARES") || !strings.Contains(page, "1.000,00") {
		t.Errorf("la pantalla debía mostrar el cambio registrado:\n%s", page)
	}

	if accounting := body(t, get(t, client, ts.URL+"/meses/2026-11/contabilidad")); !strings.Contains(accounting, "Cambio de divisas") {
		t.Errorf("el resumen de Contabilidad debía mostrar el cambio:\n%s", accounting)
	}

	// Sobregiro: se rechaza con el mensaje del almacén y no se guarda.
	over := map[string]string{"csrf": csrf, "entrego_monto": "9.999.999,00", "entrego_moneda": "cop", "recibio_monto": "1,00", "recibio_moneda": "usd"}
	resp = postEncoded(t, client, ts, "/meses/2026-11/cambios", ts.URL, over)
	_ = resp.Body.Close()

	if page := body(t, get(t, client, ts.URL+path)); !strings.Contains(page, store.ErrNotEnoughFunds.Error()) {
		t.Errorf("debía explicar que no alcanza el saldo:\n%s", page)
	}

	if list, _ := db.Exchanges("2026-11"); len(list) != 1 {
		t.Errorf("el sobregiro no debía guardarse: %d", len(list))
	}

	// Anular: confirma por POST; un cambio de otro mes no se toca.
	resp = postEncoded(t, client, ts, "/meses/2026-10/cambios/1/anular", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("un cambio que no es de ese mes debía dar 404: %d", resp.StatusCode)
	}

	resp = postEncoded(t, client, ts, "/meses/2026-11/cambios/"+strconv.FormatInt(list[0].ID, 10)+"/anular", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	if after, _ := db.Exchanges("2026-11"); resp.StatusCode != http.StatusSeeOther || len(after) != 0 {
		t.Errorf("debía anularse el cambio: %d %+v", resp.StatusCode, after)
	}
}

func rat(text string) *big.Rat {
	value, _ := new(big.Rat).SetString(text)

	return value
}
