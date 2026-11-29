package web

import (
	"bytes"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/contabilidad"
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

func TestDescargarLaHojaOficialDeContabilidad(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	resp, data := bajar(t, client, ts.URL+"/plantillas/contabilidad.xlsx")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != excelMIME || !strings.Contains(resp.Header.Get("Content-Disposition"), "contabilidad-sectorial.xlsx") {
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

	if sheets := file.GetSheetList(); len(sheets) != 1 {
		t.Errorf("la hoja de contabilidad debía ser de una sola hoja: %v", sheets)
	}

	if got, _ := file.GetCellValue("Contabilidad Mensual", "A1"); got != "CONTABILIDAD MENSUAL" {
		t.Errorf("título inesperado: %q", got)
	}

	// Con ?mes la hoja ya trae las fechas del mes.
	resp, data = bajar(t, client, ts.URL+"/plantillas/contabilidad.xlsx?mes=2026-11")
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Disposition"), "contabilidad-sectorial-2026-11.xlsx") {
		t.Fatalf("la descarga del mes no es la esperada: %d %q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}

	dated := filepath.Join(t.TempDir(), "n.xlsx")
	if err := os.WriteFile(dated, data, 0o600); err != nil {
		t.Fatal(err)
	}

	read, err := contabilidad.Read(dated)
	if err != nil || read.From.Format("2006-01-02") != "2026-11-01" || read.To.Format("2006-01-02") != "2026-11-30" {
		t.Errorf("la hoja del mes debía traer sus fechas: %+v %v", read, err)
	}
}

// accountingFile llena la hoja oficial de contabilidad de noviembre de 2026 con las líneas dadas.
func accountingFile(t *testing.T, lines ...contabilidad.Line) []byte {
	t.Helper()

	dir := t.TempDir()
	template := filepath.Join(dir, "plantilla.xlsx")

	if err := os.WriteFile(template, accountingTemplate, 0o600); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "hoja.xlsx")
	statement := contabilidad.Statement{
		From: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Lines: lines,
	}

	if err := contabilidad.Write(template, out, statement); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func cop(text string) *big.Rat {
	value, _ := new(big.Rat).SetString(text)

	return value
}

func TestImportarAsientosDesdeLaPantalla(t *testing.T) {
	db := seedDB(t)
	server, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	csrf := csrfOf(t, client, ts, "/meses/2026-11/asientos")

	page := body(t, get(t, client, ts.URL+"/meses/2026-11/asientos"))
	for _, want := range []string{"Importar los egresos desde Excel", "/plantillas/contabilidad.xlsx?mes=2026-11", "Importar egresos", `action="/meses/2026-11/asientos/importar"`} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla debía contener %q", want)
		}
	}

	// Con un error: no se guarda nada y se dice la fila.
	bad := accountingFile(t, contabilidad.Line{Code: "E-121", Reference: "R1", COP: cop("100")}, contabilidad.Line{Code: "E-122", COP: cop("-5")})
	resp := multipartPost(t, client, ts, "/meses/2026-11/asientos/importar", map[string]string{"csrf": csrf}, "archivo", "asientos.xlsx", bad)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("debía volver por PRG: %d", resp.StatusCode)
	}

	if postings, _ := db.Postings("2026-11"); len(postings) != 0 {
		t.Fatalf("con un error no debía guardarse nada: %d", len(postings))
	}

	page = body(t, get(t, client, ts.URL+"/meses/2026-11/asientos"))
	if !strings.Contains(page, "E-122:") || !strings.Contains(page, "No se importó nada") {
		t.Errorf("debía decir qué cuenta falló:\n%s", page)
	}

	// Todo bien: se registran.
	good := accountingFile(t, contabilidad.Line{Code: "E-121", Reference: "R1", COP: cop("100")}, contabilidad.Line{Code: "E-122", Reference: "R2", VES: cop("50.25")}, contabilidad.Line{Code: "I-101", COP: cop("999")})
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

func fourOfferingsUpload(t *testing.T) []byte {
	t.Helper()

	data, err := plantilla.WriteTemplate(plantilla.TemplateOptions{Month: "2026-12", Rows: []plantilla.TemplateRow{
		{Church: "A", Code: "C1", Cedula: "10133547", Kind: "Titular", Pastor: "ANA"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	_ = file.SetCellValue("REPORTES", "AQ3", 45000) // cuarta ofrenda, pesos

	var out bytes.Buffer
	if err := file.Write(&out); err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

func TestImportarMuestraCuatroOfrendasConDescripcionYNivel(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/importar"))
	for _, want := range []string{"Descripción de la ofrenda 1", "Descripción de la ofrenda 4", `name="nombre4"`, `name="nivel4"`, "Por ejemplo, Ofrenda regional", "safipuv.org", "Descargar plantilla de reportes"} {
		if !strings.Contains(page, want) {
			t.Errorf("Importar debía contener %q", want)
		}
	}

	csrf := csrfOf(t, client, ts, "/importar")
	resp := importConfirmed(t, client, ts, map[string]string{
		"csrf": csrf, "mes": "2026-12", "usd": "900", "cop": "4", "convencion": "nation",
		"nombre4": "Ofrenda de la convención regional", "nivel4": "region",
	}, "archivo", "reporte.xlsx", fourOfferingsUpload(t))
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/meses/2026-12" {
		t.Fatalf("debía importar y llevar al mes: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// La descripción escrita en el formulario queda como nombre de la cuarta ofrenda.
	page = body(t, get(t, client, ts.URL+"/meses/2026-12"))
	if !strings.Contains(strings.ToUpper(page), "OFRENDA DE LA CONVENCIÓN REGIONAL") {
		t.Errorf("el reporte del mes debía mostrar la descripción de la cuarta ofrenda:\n%s", page)
	}

	// Un nombre demasiado largo se rechaza con su error junto al campo.
	csrf = csrfOf(t, client, ts, "/importar")
	resp = multipartPost(t, client, ts, "/importar", map[string]string{
		"csrf": csrf, "mes": "2027-01", "usd": "900", "cop": "4", "convencion": "nation",
		"nombre4": strings.Repeat("B", 61), "nivel4": "region",
	}, "archivo", "reporte.xlsx", fourOfferingsUpload(t))
	_ = resp.Body.Close()

	page = body(t, get(t, client, ts.URL+"/importar"))
	if !strings.Contains(page, "hasta 60 caracteres") {
		t.Errorf("el nombre largo debía mostrar su error junto al campo:\n%s", page)
	}
}

// Lo que ve el usuario habla de safipuv.org, no de v4: nombre interno que no debe aparecer en las pantallas.
func TestLasPantallasNoMencionanV4(t *testing.T) {
	db := panelDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	svg := regexp.MustCompile(`(?s)<svg.*?</svg>`)
	v4 := regexp.MustCompile(`(?i)\bv4\b`)

	for _, path := range []string{"/", "/importar", "/panel", "/pastores", "/fondos", "/unica", "/copias", "/cadena", "/deduccion-especial", "/actualizaciones", "/identidad",
		"/meses/2026-11", "/meses/2026-11/contabilidad", "/meses/2026-11/asientos", "/meses/2026-11/envios", "/meses/2026-11/matriz"} {
		page := svg.ReplaceAllString(body(t, get(t, client, ts.URL+path)), "")
		if found := v4.FindString(page); found != "" {
			index := v4.FindStringIndex(page)[0]
			t.Errorf("%s menciona %q: …%s…", path, found, page[max(index-60, 0):min(index+60, len(page))])
		}
	}
}

// uploadWith arma una plantilla del mes con tres pastores y los montos dados (celda → monto).
func uploadWith(t *testing.T, month string, cells map[string]float64) []byte {
	t.Helper()

	data, err := plantilla.WriteTemplate(plantilla.TemplateOptions{Month: month, Rows: []plantilla.TemplateRow{
		{Church: "A", Code: "C1", Cedula: "10133547", Kind: "Titular", Pastor: "ANA"},
		{Church: "A", Code: "C1", Cedula: "21551267", Kind: "Adjunto", Pastor: "JUAN"},
		{Church: "B", Code: "C2", Cedula: "30111222", Kind: "Titular", Pastor: "LUIS"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	for cell, value := range cells {
		_ = file.SetCellValue("REPORTES", cell, value)
	}

	var out bytes.Buffer
	if err := file.Write(&out); err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

func TestElInicioDiceCuantosPastoresYLaConvencionSoloSiHay(t *testing.T) {
	_, ts := newServer(t, openEmptyDB(t))
	client := newClient(t)
	login(t, client, ts)

	if !strings.Contains(body(t, get(t, client, ts.URL+"/importar")), "No hay convención este mes") {
		t.Error("Importar debía permitir dejar la convención sin elegir")
	}

	// Enero: 3 pastores, 5 líneas de montos y sin convención. No se pide el nivel.
	csrf := csrfOf(t, client, ts, "/importar")
	resp := importConfirmed(t, client, ts, map[string]string{"csrf": csrf, "usd": "390.58", "cop": "9.41", "convencion": ""},
		"archivo", "enero.xlsx", uploadWith(t, "2026-01", map[string]float64{"M3": 100000, "K3": 500, "N3": 2, "M4": 40000, "M5": 70000}))
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/meses/2026-01" {
		t.Fatalf("enero debía importarse sin pedir convención: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	home := body(t, get(t, client, ts.URL+"/"))
	if !strings.Contains(home, "3 pastores") || strings.Contains(home, "5 pastores") {
		t.Errorf("el inicio debía decir 3 pastores (no las 5 líneas de montos):\n%s", home)
	}

	if strings.Contains(home, "Convención:") {
		t.Error("un mes sin montos de convención no debía mostrar su nivel")
	}

	if strings.Contains(body(t, get(t, client, ts.URL+"/meses/2026-01")), "Convención del mes") {
		t.Error("un mes sin montos de convención no debía ofrecer elegir su nivel")
	}

	// Febrero trae convención: sin nivel se pide con su error junto al campo; con nivel se importa y se muestra.
	february := uploadWith(t, "2026-02", map[string]float64{"M3": 100000, "V3": 30000})
	csrf = csrfOf(t, client, ts, "/importar")
	resp = multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf, "usd": "390.58", "cop": "9.41", "convencion": ""}, "archivo", "febrero.xlsx", february)
	_ = resp.Body.Close()

	if page := body(t, get(t, client, ts.URL+"/importar")); !strings.Contains(page, "Revise este campo") {
		t.Errorf("sin nivel y con convención debía marcarse el campo:\n%s", page)
	}

	csrf = csrfOf(t, client, ts, "/importar")
	resp = importConfirmed(t, client, ts, map[string]string{"csrf": csrf, "usd": "390.58", "cop": "9.41", "convencion": "nation"}, "archivo", "febrero.xlsx", february)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/meses/2026-02" {
		t.Fatalf("febrero con nivel debía importarse: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	home = body(t, get(t, client, ts.URL+"/"))
	if !strings.Contains(home, "Convención: Nacional") {
		t.Errorf("el nivel debía decir Nacional y no Nación:\n%s", home)
	}

	if strings.Contains(home, "Nación") {
		t.Error("el programa ya no debe decir «Nación» para el nivel")
	}

	if !strings.Contains(body(t, get(t, client, ts.URL+"/meses/2026-02")), "Convención del mes") {
		t.Error("un mes con convención debía ofrecer elegir su nivel")
	}
}
