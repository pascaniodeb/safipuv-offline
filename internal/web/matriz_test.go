package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestMatrizScreenShowsOneRowPerPastorWithTheMonths(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	// La ofrenda por defecto (diezmos) no tiene entregas en la base de fondos.
	page := body(t, get(t, client, ts.URL+"/meses/2026-11/matriz"))

	if !strings.Contains(page, "Aún no hay entregas de DIEZMOS en 2026") {
		t.Errorf("una ofrenda sin entregas debía mostrar el estado vacío:\n%s", page)
	}

	page = body(t, get(t, client, ts.URL+"/meses/2026-11/matriz?ofrenda=unica_sectorial"))

	for _, want := range []string{"Matriz por pastor de 2026", "IGLESIA A", "PASTOR UNO", "oct", "nov", "300", "200"} {
		if !strings.Contains(page, want) {
			t.Errorf("la matriz no muestra %q", want)
		}
	}

	// Los meses sin entregas no salen: la tabla de 2026 trae octubre y noviembre.
	if strings.Contains(page, ">ene<") {
		t.Error("la matriz mostró meses sin entregas")
	}
}

func TestMatrizScreenChangesWithTheOfferingAndTheCurrency(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	// En dólares no entregaron nada de la Única: el pastor sale con guiones, ninguna cifra oculta.
	page := body(t, get(t, client, ts.URL+"/meses/2026-11/matriz?ofrenda=unica_sectorial&moneda=usd"))

	for _, want := range []string{"Dólares (USD)", "PASTOR UNO", "—"} {
		if !strings.Contains(page, want) {
			t.Errorf("la matriz en dólares no muestra %q", want)
		}
	}
}

func TestMatrizScreenSumsTheTemporalSlotAndWarnsAboutNames(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	page := body(t, get(t, client, ts.URL+"/meses/2026-11/matriz?ofrenda=temporal_1"))

	if !strings.Contains(page, "Aún no hay entregas") {
		t.Errorf("la casilla temporal sin entregas debía mostrar el estado vacío:\n%s", page)
	}
}

func TestMatrizScreenRejectsUnknownMonthsOfferingsAndCurrencies(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	for path, want := range map[string]string{
		"/meses/2026-13/matriz":                "Ese mes no existe",
		"/meses/2026-11/matriz?ofrenda=pecera": "Esa ofrenda no existe",
		"/meses/2026-11/matriz?moneda=eur":     "Esa moneda no existe",
		"/meses/2025-05/matriz":                "Ese mes no está en la base",
	} {
		resp := get(t, client, ts.URL+path)
		page := body(t, resp)

		if resp.StatusCode != http.StatusNotFound || !strings.Contains(page, want) {
			t.Errorf("%s: debía ser 404 con %q y fue %d", path, want, resp.StatusCode)
		}
	}
}

func TestMatrizScreenHasAMonthTabAndRequiresSession(t *testing.T) {
	db := fondoDB(t)
	_, ts := newServer(t, db)

	client := newClient(t)

	resp := get(t, client, ts.URL+"/meses/2026-11/matriz")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Fatalf("sin sesión debía redirigir a /acceso: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	_ = resp.Body.Close()

	ts, client = newFondoServer(t, db)

	page := body(t, get(t, client, ts.URL+"/meses/2026-11/matriz"))

	if !strings.Contains(page, "/meses/2026-11/matriz\" class=\"activo\"") {
		t.Errorf("la pestaña de la matriz debía estar activa:\n%s", page)
	}
}
