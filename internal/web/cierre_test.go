package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
)

func TestCerrarElMesDesdeLaPantalla(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	if err := db.SetOpening("2026-11", accounting.NewBalance(rat("0"), rat("0"), rat("50000"))); err != nil {
		t.Fatal(err)
	}

	path := "/meses/2026-11/cierre"
	page := body(t, get(t, client, ts.URL+path))

	for _, want := range []string{"Cierre de noviembre de 2026", "Saldo con que cerraría", "Deducciones por pagar", "Cierre</a>", `action="/meses/2026-11/cierre"`, "Cerrar noviembre de 2026", `name="aceptar_pendientes"`} {
		if !strings.Contains(page, want) {
			t.Errorf("la revisión debía contener %q", want)
		}
	}

	csrf := csrfOf(t, client, ts, path)

	// Sin CSRF y con origen ajeno: rechazo, nada cerrado.
	if resp := postEncoded(t, client, ts, path, ts.URL, map[string]string{"aceptar_pendientes": "si"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	if resp := postEncoded(t, client, ts, path, "http://otro.example", map[string]string{"csrf": csrf, "aceptar_pendientes": "si"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	// Con deducciones pendientes hay que aceptarlo expresamente.
	resp := postEncoded(t, client, ts, path, ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	if closure, _ := db.Closure("2026-11"); closure != nil {
		t.Fatal("sin aceptar las deducciones pendientes no debía cerrarse")
	}

	if page = body(t, get(t, client, ts.URL+path)); !strings.Contains(page, "Quedan deducciones por pagar") {
		t.Errorf("debía explicar por qué no cerró:\n%s", page)
	}

	// Aceptado: se cierra y la pantalla lo dice.
	resp = postEncoded(t, client, ts, path, ts.URL, map[string]string{"csrf": csrf, "aceptar_pendientes": "si"})
	_ = resp.Body.Close()

	if closure, _ := db.Closure("2026-11"); resp.StatusCode != http.StatusSeeOther || closure == nil {
		t.Fatalf("debía cerrarse el mes: %d", resp.StatusCode)
	}

	page = body(t, get(t, client, ts.URL+path))
	for _, want := range []string{"Mes cerrado", "Con este saldo abre el mes siguiente", "Reabrir el mes para corregirlo", "Mes cerrado: el mes siguiente abre con este saldo"} {
		if !strings.Contains(page, want) {
			t.Errorf("el mes cerrado debía mostrar %q", want)
		}
	}

	// Un mes cerrado rechaza cambios con un mensaje claro, sin guardar.
	form := map[string]string{"csrf": csrf, "entrego_monto": "1,00", "entrego_moneda": "cop", "recibio_monto": "1,00", "recibio_moneda": "usd"}
	resp = postEncoded(t, client, ts, "/meses/2026-11/cambios", ts.URL, form)
	_ = resp.Body.Close()

	if list, _ := db.Exchanges("2026-11"); len(list) != 0 {
		t.Errorf("un mes cerrado no admite cambios de divisas: %+v", list)
	}

	if page = body(t, get(t, client, ts.URL+"/meses/2026-11/asientos")); !strings.Contains(page, "el mes está cerrado") {
		t.Errorf("debía explicar que el mes está cerrado:\n%s", page)
	}

	// Reabrir: vuelve a admitir cambios.
	resp = postEncoded(t, client, ts, path+"/reabrir", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	if closure, _ := db.Closure("2026-11"); resp.StatusCode != http.StatusSeeOther || closure != nil {
		t.Errorf("debía reabrirse el mes: %d", resp.StatusCode)
	}
}

func TestElMesDelLibroNoSeCierraYUnoInexistenteNoExiste(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	if page := body(t, get(t, client, ts.URL+"/meses/2026-10/cierre")); !strings.Contains(page, "Mes de historial") || strings.Contains(page, "Cerrar octubre") {
		t.Errorf("un mes del libro no se cierra:\n%s", page)
	}

	if resp := get(t, client, ts.URL+"/meses/2027-05/cierre"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("un mes inexistente debía dar 404: %d", resp.StatusCode)
	}
}

func TestAlCerrarElMesSiguienteQuedaAbiertoConElSaldoYSeImportaDesdeInicio(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	if err := db.SetOpening("2026-11", accounting.NewBalance(rat("1000"), rat("50"), rat("90000"))); err != nil {
		t.Fatal(err)
	}

	if home := body(t, get(t, client, ts.URL+"/")); strings.Contains(home, "está abierto") {
		t.Error("sin ningún mes cerrado no debía anunciarse un mes abierto")
	}

	closure, err := db.CloseMonth("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	// En Inicio aparece diciembre abierto con el saldo del cierre y el acceso a importar sus reportes.
	home := body(t, get(t, client, ts.URL+"/"))
	for _, want := range []string{"diciembre de 2026 está abierto", "Importe sus reportes", `href="/importar?mes=2026-12"`, "Importar los reportes de diciembre de 2026"} {
		if !strings.Contains(home, want) {
			t.Errorf("Inicio debía contener %q", want)
		}
	}

	_ = closure

	// El cierre lo dice, y el formulario de importar abre con el mes ya puesto.
	if page := body(t, get(t, client, ts.URL+"/meses/2026-11/cierre")); !strings.Contains(page, "Mes siguiente") || !strings.Contains(page, "diciembre de 2026 está abierto con este saldo") {
		t.Errorf("Cierre debía anunciar el mes siguiente:\n%s", page)
	}

	if page := body(t, get(t, client, ts.URL+"/importar?mes=2026-12")); !strings.Contains(page, `name="mes" value="2026-12"`) {
		t.Error("Importar debía abrir con el mes puesto")
	}

	if page := body(t, get(t, client, ts.URL+"/importar?mes=no-es-mes")); strings.Contains(page, "no-es-mes") {
		t.Error("un mes inválido no debía rellenar el formulario")
	}

	// Al importar sus reportes, deja de ser «abierto sin reportes» y su apertura es el saldo de cierre.
	csrf := csrfOf(t, client, ts, "/importar")
	resp := importConfirmed(t, client, ts, map[string]string{"csrf": csrf, "mes": "2026-12", "convencion": "nation"}, "archivo", "diciembre.xlsx",
		sampleXLSX(t, "2026-12", "500 Bs por dólar y 5 pesos por bolívar", "COLECTA", map[int]any{sample.Cell(0, 0): 10}))
	_ = resp.Body.Close()

	if home = body(t, get(t, client, ts.URL+"/")); strings.Contains(home, "diciembre de 2026 está abierto") {
		t.Error("con sus reportes importados ya no debía anunciarse como abierto sin reportes")
	}

	if page := body(t, get(t, client, ts.URL+"/meses/2026-11/cierre")); !strings.Contains(page, "ya tiene sus reportes y abre con este saldo") {
		t.Errorf("Cierre debía decir que diciembre ya tiene sus reportes:\n%s", page)
	}

	statement, err := db.Statement("2026-12")
	if err != nil || statement.Opening.COP.Cmp(closure.Closing.COP) != 0 || statement.Opening.USD.Cmp(closure.Closing.USD) != 0 {
		t.Errorf("diciembre debía abrir con el saldo de cierre de noviembre: %v", err)
	}
}
