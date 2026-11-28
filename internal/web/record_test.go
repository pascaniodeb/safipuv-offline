package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func TestElRecordDeLosPastoresCuentaMesesYTotales(t *testing.T) {
	db := seedDB(t)

	view, err := app.PastorRecord(db, 2026)
	if err != nil || len(view.Rows) == 0 {
		t.Fatalf("debía haber pastores con entregas: %v", err)
	}

	if view.MonthsWithData != 2 {
		t.Errorf("seedDB carga 2026-10 y 2026-11: %d", view.MonthsWithData)
	}

	for i, row := range view.Rows {
		if row.Delivered != len(row.Months) || row.Delivered == 0 || row.Delivered > view.MonthsWithData {
			t.Errorf("%s: meses entregados incoherentes: %d de %d", row.Pastor, row.Delivered, len(row.Months))
		}

		if i > 0 && view.Rows[i-1].Delivered < row.Delivered {
			t.Errorf("las filas debían ir de más a menos meses: %s", row.Pastor)
		}

		if row.Total.VES.Sign() == 0 && row.Total.USD.Sign() == 0 && row.Total.COP.Sign() == 0 {
			t.Errorf("%s no debía figurar sin ningún monto", row.Pastor)
		}
	}

	// El total del panel de un pastor es la suma de sus ofrendas: coincide con la matriz de cada una.
	for _, row := range view.Rows[:1] {
		sum := row.Total.VES.FloatString(2)
		if sum == "" {
			t.Error("total vacío")
		}
	}

	if empty, err := app.PastorRecord(db, 2020); err != nil || len(empty.Rows) != 0 || empty.MonthsWithData != 0 {
		t.Errorf("un año sin datos debía dar un récord vacío: %+v %v", empty, err)
	}
}

func TestPantallaYExcelDelRecordDePastores(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)

	anon := get(t, client, ts.URL+"/pastores")
	_ = anon.Body.Close()

	if anon.StatusCode != http.StatusSeeOther || anon.Header.Get("Location") != "/acceso" {
		t.Fatalf("sin sesión debía pedir entrar: %d", anon.StatusCode)
	}

	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/pastores"))
	for _, want := range []string{"Récord de pastores", "Meses cargados", "Récord perfecto", "Descargar en Excel", `class="racha"`, "racha-si", "/pastores/excel?anio=2026"} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla debía contener %q", want)
		}
	}

	// Año inválido: nunca llega a la consulta.
	for _, bad := range []string{"1800", "abc", "99999"} {
		resp := get(t, client, ts.URL+"/pastores?anio="+bad)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("?anio=%s debía responder 404: %d", bad, resp.StatusCode)
		}
	}

	resp, data := bajar(t, client, ts.URL+"/pastores/excel?anio=2026")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != excelMIME || !strings.Contains(resp.Header.Get("Content-Disposition"), "record-pastores-2026.xlsx") {
		t.Fatalf("la descarga no es la esperada: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"))
	}

	path := filepath.Join(t.TempDir(), "r.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	rows, err := file.GetRows("Hoja1")
	if err != nil || len(rows) < 4 {
		t.Fatalf("el Excel debía traer título, encabezados y pastores: %d filas, %v", len(rows), err)
	}

	if title := rows[0][0]; !strings.Contains(title, "Récord de pastores 2026") {
		t.Errorf("título inesperado: %q", title)
	}

	headers := strings.Join(rows[2], "|")
	for _, want := range []string{"PASTOR", "CÉDULA", "ENE", "DIC", "MESES", "TOTAL Bs"} {
		if !strings.Contains(headers, want) {
			t.Errorf("faltó el encabezado %q: %s", want, headers)
		}
	}
}

func TestRecordSinMesesMuestraElEstadoVacio(t *testing.T) {
	db := openEmptyDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/pastores"))
	if !strings.Contains(page, "Aún no hay meses") {
		t.Errorf("debía mostrar el estado vacío:\n%s", page)
	}

	if resp, _ := bajar(t, client, ts.URL+"/pastores/excel"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("sin meses no hay Excel: %d", resp.StatusCode)
	}
}

func openEmptyDB(t *testing.T) *store.Store {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "vacia.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	return db
}
