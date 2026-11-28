package web

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
)

func bajar(t *testing.T, client *http.Client, url string) (*http.Response, []byte) {
	t.Helper()

	resp := get(t, client, url)

	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return resp, data
}

func TestDescargarLaPlantillaDeReportesConLosPastoresDelUltimoMes(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)

	anon := get(t, client, ts.URL+"/plantillas/reportes.xlsx")
	_ = anon.Body.Close()

	if anon.StatusCode != http.StatusSeeOther || anon.Header.Get("Location") != "/acceso" {
		t.Fatalf("sin sesión debía pedir entrar: %d %s", anon.StatusCode, anon.Header.Get("Location"))
	}

	login(t, client, ts)

	resp, data := bajar(t, client, ts.URL+"/plantillas/reportes.xlsx")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != excelMIME {
		t.Fatalf("la descarga debía ser un Excel: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// seedDB tiene cargado 2026-11: la plantilla sin mes es la de 2026-12.
	if disposition := resp.Header.Get("Content-Disposition"); !strings.Contains(disposition, "plantilla-reportes-2026-12.xlsx") {
		t.Errorf("el nombre debía llevar el mes siguiente: %q", disposition)
	}

	path := filepath.Join(t.TempDir(), "descargada.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	sheet, err := plantilla.Read(path)
	if err != nil {
		t.Fatalf("el importador debía poder leer la plantilla descargada: %v", err)
	}

	roster, _, _ := db.Roster()
	if sheet.Month != "2026-12" || len(sheet.Rows) != len(roster) || len(roster) == 0 {
		t.Fatalf("la plantilla debía traer el mes y los %d pastores del último mes: mes %q, %d filas", len(roster), sheet.Month, len(sheet.Rows))
	}

	// Con mes explícito, y un mes inválido se rechaza.
	if resp, _ := bajar(t, client, ts.URL+"/plantillas/reportes.xlsx?mes=2027-03"); !strings.Contains(resp.Header.Get("Content-Disposition"), "2027-03") {
		t.Errorf("con ?mes= el nombre debía llevar ese mes: %q", resp.Header.Get("Content-Disposition"))
	}

	if resp, _ := bajar(t, client, ts.URL+"/plantillas/reportes.xlsx?mes=2026-13"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("un mes inválido debía rechazarse: %d", resp.StatusCode)
	}

	if resp, _ := bajar(t, client, ts.URL+"/plantillas/reportes.xlsx?mes=../../etc"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("un mes con texto raro debía rechazarse: %d", resp.StatusCode)
	}
}

func TestDescargarLaPlantillaDeContabilidad(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	resp, data := bajar(t, client, ts.URL+"/plantillas/contabilidad.xlsx")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != excelMIME || !strings.Contains(resp.Header.Get("Content-Disposition"), "plantilla-contabilidad.xlsx") {
		t.Fatalf("la descarga no es la esperada: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"))
	}

	path := filepath.Join(t.TempDir(), "c.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	if got, _ := file.GetCellValue("ASIENTOS", "E1"); got != "BOLÍVARES" {
		t.Errorf("encabezado inesperado: %q", got)
	}
}

func accountingFile(t *testing.T, rows [][]any) []byte {
	t.Helper()

	data, err := app.AccountingTemplate()
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "a.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for i, row := range rows {
		for col, value := range row {
			cell, _ := excelize.CoordinatesToCellName(col+1, i+2)
			_ = file.SetCellValue("ASIENTOS", cell, value)
		}
	}

	if err := file.Save(); err != nil {
		t.Fatal(err)
	}

	_ = file.Close()

	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func TestImportarAsientosDesdeLaPantalla(t *testing.T) {
	db := seedDB(t)
	server, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	csrf := csrfOf(t, client, ts, "/meses/2026-11/asientos")

	page := body(t, get(t, client, ts.URL+"/meses/2026-11/asientos"))
	for _, want := range []string{"Importar asientos desde Excel", "/plantillas/contabilidad.xlsx", `action="/meses/2026-11/asientos/importar"`} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla debía contener %q", want)
		}
	}

	// Con un error: no se guarda nada y se dice la fila.
	bad := accountingFile(t, [][]any{{"E-121", "15/11/2026", "Bien", "R1", 100, 0, 0}, {"X-1", "", "Cuenta mala", "", 5, 0, 0}})
	resp := multipartPost(t, client, ts, "/meses/2026-11/asientos/importar", map[string]string{"csrf": csrf}, "archivo", "asientos.xlsx", bad)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("debía volver por PRG: %d", resp.StatusCode)
	}

	if postings, _ := db.Postings("2026-11"); len(postings) != 0 {
		t.Fatalf("con un error no debía guardarse nada: %d", len(postings))
	}

	page = body(t, get(t, client, ts.URL+"/meses/2026-11/asientos"))
	if !strings.Contains(page, "Fila 3:") || !strings.Contains(page, "no se importó nada") && !strings.Contains(page, "No se importó nada") {
		t.Errorf("debía decir qué fila falló:\n%s", page)
	}

	// Todo bien: se registran.
	good := accountingFile(t, [][]any{{"E-121", "15/11/2026", "Pago", "R1", 100, 0, 0}, {"E-122", "", "Pago regional", "R2", "50,25", "", ""}})
	csrf = csrfOf(t, client, ts, "/meses/2026-11/asientos")
	resp = multipartPost(t, client, ts, "/meses/2026-11/asientos/importar", map[string]string{"csrf": csrf}, "archivo", "asientos.xlsx", good)
	_ = resp.Body.Close()

	postings, _ := db.Postings("2026-11")
	if resp.StatusCode != http.StatusSeeOther || len(postings) != 2 {
		t.Fatalf("debían registrarse 2 asientos: %d, %d", resp.StatusCode, len(postings))
	}

	if n := contarCopias(t, server.copiesDir); n < 1 {
		t.Error("antes de importar debía guardarse una copia de seguridad")
	}

	// Seguridad: sin CSRF y con origen ajeno se rechaza; un mes del libro no admite asientos.
	resp = multipartPost(t, client, ts, "/meses/2026-11/asientos/importar", map[string]string{"csrf": "00"}, "archivo", "a.xlsx", good)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("un CSRF malo debía rechazarse: %d", resp.StatusCode)
	}

	csrf = csrfOf(t, client, ts, "/meses/2026-11/asientos")
	resp = multipartPost(t, client, ts, "/meses/2026-10/asientos/importar", map[string]string{"csrf": csrf}, "archivo", "a.xlsx", good)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("un mes del libro debía volver con el problema explicado: %d", resp.StatusCode)
	}

	if postings, _ := db.Postings("2026-10"); len(postings) != 0 {
		t.Errorf("un mes del libro no admite asientos: %d", len(postings))
	}

	page = body(t, get(t, client, ts.URL+"/meses/2026-10/asientos"))
	if !strings.Contains(page, "viene del libro del tesorero") {
		t.Errorf("debía explicar que el mes vino del libro:\n%s", page)
	}
}
