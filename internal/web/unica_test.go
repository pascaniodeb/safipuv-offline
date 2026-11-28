package web

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func TestUnicaScreenListsWhatEachPastorGaveWithTheSignatureColumn(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	page := body(t, get(t, client, ts.URL+"/unica"))

	for _, want := range []string{"Lista de la Única", "entrega del 50 %", "IGLESIA A", "PASTOR UNO", "Firma", "2026"} {
		if !strings.Contains(page, want) {
			t.Errorf("la lista de la Única no muestra %q", want)
		}
	}

	// Entregó 500 Bs y se le entrega la mitad exacta, 250 Bs.
	if !strings.Contains(page, "500,00") || !strings.Contains(page, "250,00") {
		t.Errorf("la lista no muestra lo entregado y su mitad:\n%s", page)
	}

	// Un pastor del libro no trae cédula: la celda queda vacía, no con el nombre.
	if !strings.Contains(page, "aria-label=\"Espacio para firmar\"") {
		t.Error("la lista no muestra la columna de firma")
	}
}

func TestUnicaScreenShowsTheEmptyStateWhenNothingWasGiven(t *testing.T) {
	// La base de fondos solo trae 2026: pedir 2025 lista el año sin entregas.
	ts, client := newFondoServer(t, fondoDB(t))

	page := body(t, get(t, client, ts.URL+"/unica?anio=2025"))

	if !strings.Contains(page, "Aún no hay entregas de la Única en 2025") {
		t.Errorf("un año sin entregas debía mostrar el estado vacío:\n%s", page)
	}
}

func TestUnicaScreenShowsTheEmptyStateWithoutMonths(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/vacia.sqlite")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	ts, client := newFondoServer(t, db)

	page := body(t, get(t, client, ts.URL+"/unica"))

	if !strings.Contains(page, "Aún no hay meses") {
		t.Errorf("sin meses debía verse el estado vacío:\n%s", page)
	}
}

func TestUnicaScreenRejectsBadYears(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	for _, year := range []string{"1999", "texto", "2026-1"} {
		resp := get(t, client, ts.URL+"/unica?anio="+year)
		page := body(t, resp)

		if resp.StatusCode != http.StatusNotFound || !strings.Contains(page, "Ese año no existe") {
			t.Errorf("el año %q debía dar 404 y fue %d", year, resp.StatusCode)
		}
	}
}

// Con el libro real (SAFIPUV_BOOK): la lista de la Única en pantalla debe ser la misma que la
// hoja de control del tesorero, pastor por pastor: 37 con entrega.
func TestRealBookUnicaScreenMatchesTheControlSheet(t *testing.T) {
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

	_, ts := newServer(t, db)

	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/unica?anio=2026"))

	// Cada fila de la tabla lleva su celda de iglesia: las filas con entrega son 37.
	rows := strings.Count(page, "data-label=\"Iglesia\"") - 1 // menos la fila del total
	if rows != 37 {
		t.Errorf("la lista mostró %d pastores con entrega y la hoja de control trae 37", rows)
	}
}
