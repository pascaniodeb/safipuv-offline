package web

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/contabilidad"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
)

func TestExcelDownloadsRequireSession(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)

	client := newClient(t)

	for _, path := range []string{
		"/meses/2026-11/contabilidad/excel", "/meses/2026-11/matriz/excel",
		"/unica/excel", "/fondos/abisop/excel",
	} {
		resp := get(t, client, ts.URL+path)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
			t.Errorf("%s sin sesión debía redirigir a /acceso: %d %s", path, resp.StatusCode, resp.Header.Get("Location"))
		}

		_ = resp.Body.Close()
	}
}

// downloads abre cada descarga y devuelve su respuesta con el cuerpo completo.
func download(t *testing.T, client *http.Client, tsURL, path string) *http.Response {
	t.Helper()

	resp := get(t, client, tsURL+path)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s debía descargar con 200 y fue %d", path, resp.StatusCode)
	}

	return resp
}

func TestExcelDownloadsHaveTheRightTypeAndASpanishName(t *testing.T) {
	db := seedDB(t)
	ts, client := newFondoServer(t, db)

	opening, err := app.ParseVEBalance("2.500", "20", "1.000")
	if err != nil {
		t.Fatal(err)
	}

	if err := app.SetOpening(db, "2026-11", opening); err != nil {
		t.Fatal(err)
	}

	if err := db.SetFundOpening("abisop", "2026-11", bal("0", "0", "100")); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ path, filename string }{
		{"/meses/2026-11/contabilidad/excel", "contabilidad-sectorial-2026-11.xlsx"},
		{"/meses/2026-11/matriz/excel?ofrenda=diezmos&moneda=ves", "matriz-diezmos-2026-ves.xlsx"},
		{"/unica/excel?anio=2026", "unica-sectorial-2026.xlsx"},
		{"/fondos/abisop/excel", "fondo-abisop-2026-11.xlsx"},
	} {
		resp := download(t, client, ts.URL, c.path)

		if got := resp.Header.Get("Content-Type"); got != excelMIME {
			t.Errorf("%s: Content-Type %q", c.path, got)
		}

		disposition := resp.Header.Get("Content-Disposition")
		if !strings.HasPrefix(disposition, "attachment; filename=") || !strings.Contains(disposition, c.filename) {
			t.Errorf("%s: Content-Disposition %q, se esperaba %q", c.path, disposition, c.filename)
		}

		data := body(t, resp)

		// Un libro .xlsx empieza con el paquete ZIP: PK.
		if !strings.HasPrefix(data, "PK") {
			t.Errorf("%s: la descarga no parece un libro de Excel", c.path)
		}
	}
}

func TestExcelDownloadsRejectBadRequests(t *testing.T) {
	ts, client := newFondoServer(t, fondoDB(t))

	for _, c := range []struct{ path, want string }{
		{"/meses/2026-13/contabilidad/excel", "Ese mes no existe"},
		{"/meses/2025-05/contabilidad/excel", "Ese mes no está en la base"},
		{"/meses/2026-11/matriz/excel?ofrenda=pecera", "Esa ofrenda no existe"},
		{"/meses/2026-11/matriz/excel?moneda=eur", "Esa moneda no existe"},
		{"/unica/excel?anio=1800", "año"},
		{"/fondos/otra/excel", "Ese fondo no existe"},
		{"/fondos/unica/excel", "no tiene saldo de apertura"},
	} {
		resp := get(t, client, ts.URL+c.path)
		page := body(t, resp)

		if resp.StatusCode != http.StatusNotFound || !strings.Contains(page, c.want) {
			t.Errorf("%s: debía ser 404 con %q y fue %d", c.path, c.want, resp.StatusCode)
		}
	}
}

// bytesOf lee el cuerpo de una respuesta de descarga.
func bytesOf(t *testing.T, resp *http.Response) []byte {
	t.Helper()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	return data
}

// sameWorkbook compara dos libros de Excel celda por celda: hojas, valores y formato de número.
func sameWorkbook(t *testing.T, aPath, bPath string) {
	t.Helper()

	fileA, err := excelize.OpenFile(aPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = fileA.Close() }()

	fileB, err := excelize.OpenFile(bPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = fileB.Close() }()

	sheetsA, sheetsB := fileA.GetSheetList(), fileB.GetSheetList()
	if strings.Join(sheetsA, ",") != strings.Join(sheetsB, ",") {
		t.Fatalf("hojas distintas: %v contra %v", sheetsA, sheetsB)
	}

	for _, sheet := range sheetsA {
		rowsA, err := fileA.GetRows(sheet, excelize.Options{RawCellValue: true})
		if err != nil {
			t.Fatal(err)
		}

		rowsB, err := fileB.GetRows(sheet, excelize.Options{RawCellValue: true})
		if err != nil {
			t.Fatal(err)
		}

		if len(rowsA) != len(rowsB) {
			t.Fatalf("%s: %d filas contra %d", sheet, len(rowsA), len(rowsB))
		}

		for i, rowA := range rowsA {
			rowB := rowsB[i]
			if strings.Join(rowA, "|") != strings.Join(rowB, "|") {
				t.Fatalf("%s fila %d: %v contra %v", sheet, i+1, rowA, rowB)
			}
		}
	}
}

// TestAccountingExcelDownloadIsIdenticalToTheCLIExport compara la descarga de la interfaz, celda
// por celda, con lo que escribe el comando export-accounting con la misma plantilla y los mismos
// datos.
func TestAccountingExcelDownloadIsIdenticalToTheCLIExport(t *testing.T) {
	db := seedDB(t)
	ts, client := newFondoServer(t, db)

	opening, err := app.ParseVEBalance("2.500", "20", "1.000")
	if err != nil {
		t.Fatal(err)
	}

	if err := app.SetOpening(db, "2026-11", opening); err != nil {
		t.Fatal(err)
	}

	resp := download(t, client, ts.URL, "/meses/2026-11/contabilidad/excel")
	webBytes := bytesOf(t, resp)

	// El mismo archivo que produce la terminal: plantilla, mes y sector vacío, como la web.
	result, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	result.Statement.Sector = ""

	dir := t.TempDir()
	templatePath := filepath.Join(dir, "oficial.xlsx")
	outPath := filepath.Join(dir, "cli.xlsx")

	if err := os.WriteFile(templatePath, accountingTemplate, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := contabilidad.Write(templatePath, outPath, result.Statement); err != nil {
		t.Fatal(err)
	}

	webPath := filepath.Join(dir, "web.xlsx")
	if err := os.WriteFile(webPath, webBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	sameWorkbook(t, webPath, outPath)
}

// TestQueryExcelDownloadMatchesTheSharedTable comprueba que la matriz y la lista descargadas son
// byte por byte las mismas tablas que escribe la terminal con internal/app.
func TestQueryExcelDownloadMatchesTheSharedTable(t *testing.T) {
	db := seedDB(t)
	ts, client := newFondoServer(t, db)

	resp := download(t, client, ts.URL, "/meses/2026-11/matriz/excel?ofrenda=diezmos&moneda=ves")
	webBytes := bytesOf(t, resp)

	matrix, err := db.OfferingMatrix(engine.Diezmos, 2026)
	if err != nil {
		t.Fatal(err)
	}

	view, err := app.BuildMatrixView(matrix, "ves")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "matriz.xlsx")
	if err := writeTable(path, view.Table); err != nil {
		t.Fatal(err)
	}

	webPath := filepath.Join(t.TempDir(), "web-matriz.xlsx")
	if err := os.WriteFile(webPath, webBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	sameWorkbook(t, webPath, path)
}

// TestExcelDownloadNoPublicTempFile verifica que las descargas de Excel no dejan archivos
// temporales en /tmp: los temporales viven en la carpeta de datos de SAFIPUV y siempre se borran.
func TestExcelDownloadNoPublicTempFile(t *testing.T) {
	db := seedDB(t)

	opening, err := app.ParseVEBalance("2.500", "20", "1.000")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetOpening(db, "2026-11", opening); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFundOpening("abisop", "2026-11", bal("0", "0", "100")); err != nil {
		t.Fatal(err)
	}

	ts, client := newFondoServer(t, db)

	before := tempExcelFilesIn(t)

	for _, path := range []string{
		"/meses/2026-11/contabilidad/excel",
		"/meses/2026-11/matriz/excel?ofrenda=diezmos&moneda=ves",
		"/unica/excel?anio=2026",
		"/fondos/abisop/excel",
	} {
		resp := get(t, client, ts.URL+path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s debía descargar con 200, obtuvo %d", path, resp.StatusCode)
		}
		io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	after := tempExcelFilesIn(t)
	if len(after) != len(before) {
		t.Errorf("quedaron archivos temporales de Excel en /tmp: antes %v, después %v", before, after)
	}
}

// tempExcelFilesIn lista los archivos de /tmp con prefijos de temporales de Excel de SAFIPUV.
func tempExcelFilesIn(t *testing.T) []string {
	t.Helper()

	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var found []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "safipuv-descarga-") ||
			strings.HasPrefix(name, "safipuv-plantilla-") ||
			strings.HasPrefix(name, "safipuv-hoja-") {
			found = append(found, name)
		}
	}

	return found
}
