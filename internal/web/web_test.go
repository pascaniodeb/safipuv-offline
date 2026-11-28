package web

import (
	"bytes"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
	"github.com/pascaniodeb/safipuv-offline/store"
)

const testCode = "123456"

// seedDB crea una base con un mes del libro (historial, 2026-10), uno de la plantilla
// (2026-11) y una emergencia vigente que lo cubre.
func seedDB(t *testing.T) *store.Store {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "datos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	book := &legacy.Book{
		Year:   2026,
		Months: []legacy.MonthConfig{{Month: "2026-10", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}},
		Entries: []legacy.Entry{
			{Month: "2026-10", Church: "A", Pastor: "UNO", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "ves", Amount: "1000"},
		},
	}

	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "plantilla.xlsx")
	sample.Write(t, path, sample.Options{
		Month: "2026-11", Rates: "500 Bs por dólar y 5 pesos por bolívar",
		GroupNames: map[int]string{7: "EVANGELISMO SECTORIAL"},
	}, []sample.Row{
		{Church: "A", Code: "M1", ID: "100", Type: "Titular", Pastor: "UNO", Amounts: map[int]any{sample.Cell(0, 0): 1000, sample.Cell(0, 1): 2, sample.Cell(7, 0): 300}},
		{Church: "B", Code: "M2", ID: "200", Type: "Titular", Pastor: "DOS", Method: "EFECTIVO", Amounts: map[int]any{sample.Cell(0, 2): 5000, sample.Cell(4, 0): 300, sample.Cell(3, 0): 40}},
		{Church: "C", Code: "M3", ID: "300", Type: "Adjunto", Pastor: "TRES"},
	})

	sheet, err := plantilla.Read(path)
	if err != nil {
		t.Fatal(err)
	}

	settings := store.MonthSettings{
		Month: "2026-11", USD: "500", COP: "5", ConventionLevel: engine.LevelRegion,
		TemporaryLevels: map[engine.Key]engine.Level{engine.Temporal1: engine.LevelSector},
	}

	if err := db.ImportPlantilla(sheet, settings); err != nil {
		t.Fatal(err)
	}

	emergency := engine.Emergency{
		From: "2026-01", To: "2026-12", Percent: big.NewRat(50, 1),
		Levels: []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion},
	}

	if _, err := db.DeclareEmergency(emergency, "Emergencia de prueba para las pantallas"); err != nil {
		t.Fatal(err)
	}

	return db
}

// seedIdentity registra al tesorero de prueba: sin identidad todo lleva a la pantalla de bienvenida.
func seedIdentity(t *testing.T, db *store.Store) {
	t.Helper()

	if _, ok, _ := db.Identity(); ok {
		return
	}

	if err := db.SaveIdentity(store.Identity{SectorCode: "capital_centro_1", FirstNames: "Tesorero", LastNames: "De Prueba", Nationality: "V", Cedula: "12345678"}); err != nil {
		t.Fatal(err)
	}
}

func newServer(t *testing.T, db *store.Store) (*Server, *httptest.Server) {
	t.Helper()

	seedIdentity(t, db)

	server, err := New(Config{Store: db, Code: testCode, Log: io.Discard, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)

	return server, ts
}

// newClient devuelve un cliente con jar de cookies que no sigue redirecciones solo.
func newClient(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	return &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func do(t *testing.T, client *http.Client, method, url string, body io.Reader, contentType, origin string) *http.Response {
	t.Helper()

	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}

	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	if origin != "" {
		req.Header.Set("Origin", origin)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	return resp
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	return string(data)
}

func get(t *testing.T, client *http.Client, url string) *http.Response {
	t.Helper()

	return do(t, client, http.MethodGet, url, nil, "", "")
}

// login entra con el código de acceso y deja la cookie en el jar del cliente.
func login(t *testing.T, client *http.Client, ts *httptest.Server) {
	t.Helper()

	resp := get(t, client, ts.URL+"/?codigo="+testCode)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("entrar con el código: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	_ = resp.Body.Close()

	resp = get(t, client, ts.URL+"/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tras entrar, la raíz respondió %d", resp.StatusCode)
	}

	_ = resp.Body.Close()
}

// loginSinVerificarInicio entra con el código sin exigir que el inicio abra (en el primer arranque lleva a la bienvenida).
func loginSinVerificarInicio(t *testing.T, client *http.Client, ts *httptest.Server) {
	t.Helper()

	resp := get(t, client, ts.URL+"/?codigo="+testCode)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("entrar con el código: %d", resp.StatusCode)
	}
}

var csrfPattern = regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`)

func csrfOf(t *testing.T, client *http.Client, ts *httptest.Server, path string) string {
	t.Helper()

	page := body(t, get(t, client, ts.URL+path))
	match := csrfPattern.FindStringSubmatch(page)
	if match == nil {
		t.Fatalf("la página %s no trae token csrf", path)
	}

	return match[1]
}

func postForm(t *testing.T, client *http.Client, ts *httptest.Server, path, origin string, values map[string]string) *http.Response {
	t.Helper()

	form := make([]string, 0, len(values))
	for key, value := range values {
		form = append(form, key+"="+value)
	}

	return do(t, client, http.MethodPost, ts.URL+path, strings.NewReader(strings.Join(form, "&")),
		"application/x-www-form-urlencoded", origin)
}

func multipartPost(t *testing.T, client *http.Client, ts *httptest.Server, path string, fields map[string]string, fileField, fileName string, content []byte) *http.Response {
	t.Helper()

	var buf bytes.Buffer

	writer := multipart.NewWriter(&buf)

	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}

	if fileField != "" {
		part, err := writer.CreateFormFile(fileField, fileName)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := part.Write(content); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return do(t, client, http.MethodPost, ts.URL+path, &buf, writer.FormDataContentType(), ts.URL)
}

func TestAccessCodeFlow(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)

	// Sin sesión, la raíz manda a la pantalla de acceso.
	resp := get(t, client, ts.URL+"/")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Fatalf("sin sesión debía redirigir a /acceso: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	_ = resp.Body.Close()

	// Código equivocado en la URL: 401 con mensaje.
	resp = get(t, client, ts.URL+"/?codigo=000000")
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body(t, resp), "no es correcto") {
		t.Fatalf("código equivocado: %d", resp.StatusCode)
	}

	// Código correcto en la URL: cookie de sesión y a la raíz.
	resp = get(t, client, ts.URL+"/?codigo="+testCode)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("código correcto: %d", resp.StatusCode)
	}

	var found *http.Cookie
	for _, cookie := range cookies {
		if cookie.Name == sessionCookie {
			found = cookie
		}
	}

	if found == nil || !found.HttpOnly || found.SameSite != http.SameSiteStrictMode {
		t.Fatalf("la cookie de sesión debe ser HttpOnly y SameSite=Strict: %+v", cookies)
	}

	page := body(t, get(t, client, ts.URL+"/"))
	if !strings.Contains(page, "Inicio") {
		t.Fatalf("tras entrar no se ve el inicio:\n%s", page)
	}

	// POST /acceso sin Origin se rechaza; con Origin ajeno también.
	resp = postForm(t, client, ts, "/acceso", "", map[string]string{"codigo": testCode})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST /acceso sin Origin debía ser 403: %d", resp.StatusCode)
	}

	resp = postForm(t, client, ts, "/acceso", "http://otro.example", map[string]string{"codigo": testCode})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST /acceso con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	// POST /acceso con el código equivocado: 401.
	fresh := newClient(t)
	resp = postForm(t, fresh, ts, "/acceso", ts.URL, map[string]string{"codigo": "000000"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("código equivocado por POST debía ser 401: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	// POST /acceso con el código correcto: entra.
	resp = postForm(t, fresh, ts, "/acceso", ts.URL, map[string]string{"codigo": testCode})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /acceso correcto debía redirigir: %d", resp.StatusCode)
	}
}

func TestForeignHostIsRejected(t *testing.T) {
	_, ts := newServer(t, seedDB(t))

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
	req.Host = "servidor-ajeno.example"

	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("un Host ajeno debía ser 403: %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)

	resp := get(t, client, ts.URL+"/acceso")
	_ = resp.Body.Close()

	header := resp.Header
	csp := header.Get("Content-Security-Policy")

	for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP sin %q: %q", want, csp)
		}
	}

	if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options: %q", got)
	}

	if got := header.Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("Referrer-Policy: %q", got)
	}

	if got := header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control: %q", got)
	}

	if got := header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("no debe haber CORS: %q", got)
	}
}

func TestCSRFAndOriginOnMutations(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)
	csrf := csrfOf(t, client, ts, "/meses/2026-11")

	// Sin token CSRF: 403.
	resp := postForm(t, client, ts, "/meses/2026-11/convencion", ts.URL, map[string]string{"convencion": "region"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST sin csrf debía ser 403: %d", resp.StatusCode)
	}

	// Con token pero Origin ajeno: 403.
	resp = postForm(t, client, ts, "/meses/2026-11/convencion", "http://otro.example", map[string]string{"csrf": csrf, "convencion": "region"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	// Con token y Origin propios: redirige y cambia la convención.
	resp = postForm(t, client, ts, "/meses/2026-11/convencion", ts.URL, map[string]string{"csrf": csrf, "convencion": "district"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/meses/2026-11" {
		t.Fatalf("POST correcto debía redirigir al mes: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	page := body(t, get(t, client, ts.URL+"/meses/2026-11"))
	if !strings.Contains(page, "va a Distrito") {
		t.Errorf("el aviso debía decir que la convención va al distrito:\n%s", page)
	}

	if !regexp.MustCompile(`value="district" selected`).MatchString(page) {
		t.Errorf("el selector debía quedar en distrito:\n%s", page)
	}
}

func TestNotFoundForUnknownMonthsAndRoutes(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	for _, path := range []string{"/meses/2099-01", "/meses/2026-13", "/meses/2026-1", "/otra-cosa", "/meses/2026-11/extra"} {
		resp := get(t, client, ts.URL+path)
		page := body(t, resp)

		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: debía ser 404, dio %d", path, resp.StatusCode)
		}

		if !strings.Contains(page, "no existe") && !strings.Contains(page, "no está en la base") {
			t.Errorf("%s: mensaje de 404 poco útil: %q", path, page)
		}
	}
}

func TestInicioAndReporteWithSampleData(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	inicio := body(t, get(t, client, ts.URL+"/"))

	for _, want := range []string{"noviembre de 2026", "octubre de 2026", "Historial", "Deducción especial", "VES", "Cargar reporte", `class="chip-mes`} {
		if !strings.Contains(inicio, want) {
			t.Errorf("el inicio debía contener %q:\n%s", want, inicio)
		}
	}

	mes := body(t, get(t, client, ts.URL+"/meses/2026-11"))

	for _, want := range []string{
		"Reporte de noviembre de 2026", "DIEZMOS", "CONVENCIÓN", "ÚNICA SECTORIAL", "EVANGELISMO SECTORIAL",
		"3.000,00", "6,00", "15.000,00", // diezmos en VES, USD y COP
		"Reparto", "Sector", "Distrito", "Región", "Nacional",
		"1.350,00", "225,00", // sector y distrito del reparto
		"Deducción especial", "375,00", // 50 % de los 750 del sector en diezmos
		"Convención del mes", `name="csrf"`,
	} {
		if !strings.Contains(mes, want) {
			t.Errorf("el reporte debía contener %q:\n%s", want, mes)
		}
	}
}

func TestInicioVacio(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "vacia.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/"))
	if !strings.Contains(page, "Aún no hay meses. Importe el primero.") {
		t.Errorf("el estado vacío debía decirlo:\n%s", page)
	}
}

func TestStaticFiles(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)

	resp := get(t, client, ts.URL+"/static/css/style.css")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") {
		t.Errorf("el CSS debía servirse: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	_ = resp.Body.Close()

	resp = get(t, client, ts.URL+"/static/fonts/inter-latin-400-normal.woff2")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "font/woff2" {
		t.Errorf("la fuente debía servirse como font/woff2: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	_ = resp.Body.Close()

	resp = get(t, client, ts.URL+"/static/../main.go")
	// El mux limpia la ruta (307) o el recurso no existe (404): nunca sirve nada fuera de static/.
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusTemporaryRedirect {
		t.Errorf("intento de salir del directorio debía ser 404 o 307: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	resp = get(t, client, ts.URL+"/static/no-existe.css")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("un recurso que no existe debía ser 404: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()
}

func tempImports(t *testing.T) []string {
	t.Helper()

	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var found []string

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "safipuv-import-") {
			found = append(found, entry.Name())
		}
	}

	return found
}

func sampleXLSX(t *testing.T, month, rates string, groupName string, amounts map[int]any) []byte {
	t.Helper()

	path := filepath.Join(t.TempDir(), "plantilla.xlsx")
	sample.Write(t, path, sample.Options{Month: month, Rates: rates, GroupNames: map[int]string{7: groupName}}, []sample.Row{
		{Church: "X", Code: "N1", ID: "900", Type: "Titular", Pastor: "NUEVO", Amounts: amounts},
	})

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return content
}

func TestImportarFlujoCompleto(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)
	csrf := csrfOf(t, client, ts, "/importar")

	before := tempImports(t)

	// Importación correcta: crea el mes 2026-12 y redirige a su reporte.
	content := sampleXLSX(t, "2026-12", "500 Bs por dólar y 5 pesos por bolívar", "COLECTA ESPECIAL", map[int]any{sample.Cell(0, 0): 1500, sample.Cell(7, 0): 200})

	resp := multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf, "convencion": "nation", "nivel1": "sector"}, "archivo", "plantilla.xlsx", content)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/meses/2026-12" {
		t.Fatalf("la importación debía redirigir al mes: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	page := body(t, get(t, client, ts.URL+"/meses/2026-12"))
	for _, want := range []string{"1 creados, 0 actualizados, 0 sin cambios", "DIEZMOS", "1.500,00", "COLECTA ESPECIAL", "200,00"} {
		if !strings.Contains(page, want) {
			t.Errorf("tras importar debía verse %q:\n%s", want, page)
		}
	}

	// Reimportar lo mismo: todo sin cambios.
	csrf = csrfOf(t, client, ts, "/importar")
	resp = multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf, "convencion": "nation", "nivel1": "sector"}, "archivo", "plantilla.xlsx", content)
	_ = resp.Body.Close()

	page = body(t, get(t, client, ts.URL+"/meses/2026-12"))
	if !strings.Contains(page, "0 creados, 0 actualizados, 1 sin cambios") {
		t.Errorf("reimportar lo mismo debía dar 1 sin cambios:\n%s", page)
	}

	// Reimportar con un monto cambiado: un actualizado.
	changed := sampleXLSX(t, "2026-12", "500 Bs por dólar y 5 pesos por bolívar", "COLECTA ESPECIAL", map[int]any{sample.Cell(0, 0): 1600, sample.Cell(7, 0): 200})
	csrf = csrfOf(t, client, ts, "/importar")
	resp = multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf, "convencion": "nation", "nivel1": "sector"}, "archivo", "plantilla.xlsx", changed)
	_ = resp.Body.Close()

	page = body(t, get(t, client, ts.URL+"/meses/2026-12"))
	if !strings.Contains(page, "0 creados, 1 actualizados, 0 sin cambios") || !strings.Contains(page, "1.600,00") {
		t.Errorf("reimportar con cambio debía dar 1 actualizado y 1.600,00:\n%s", page)
	}

	// El temporal siempre queda borrado.
	if after := tempImports(t); len(after) != len(before) {
		t.Errorf("quedaron archivos temporales sin borrar: antes %v, después %v", before, after)
	}
}

func TestImportarRechazos(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)
	csrf := csrfOf(t, client, ts, "/importar")

	before := tempImports(t)

	// Sin token CSRF: 403.
	resp := multipartPost(t, client, ts, "/importar", map[string]string{"convencion": "nation"}, "archivo", "plantilla.xlsx", sampleXLSX(t, "2026-12", "", "X", map[int]any{sample.Cell(0, 0): 100}))
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST /importar sin csrf debía ser 403: %d", resp.StatusCode)
	}

	// Extensión que no es .xlsx.
	resp = multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf}, "archivo", "notas.txt", []byte("hola"))
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/importar" {
		t.Fatalf("un .txt debía redirigir a /importar: %d", resp.StatusCode)
	}

	page := body(t, get(t, client, ts.URL+"/importar"))
	if !strings.Contains(page, "Solo se aceptan archivos .xlsx") {
		t.Errorf("debía avisar del formato:\n%s", page)
	}

	// .xlsx que no es un archivo zip válido: error claro, todo o nada.
	resp = multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf, "mes": "2026-12"}, "archivo", "roto.xlsx", []byte("esto no es un xlsx"))
	_ = resp.Body.Close()

	page = body(t, get(t, client, ts.URL+"/importar"))
	if !strings.Contains(page, "no se pudo abrir la plantilla") {
		t.Errorf("un xlsx roto debía dar error claro:\n%s", page)
	}

	// La base no quedó tocada: 2026-12 no existe.
	resp = get(t, client, ts.URL+"/meses/2026-12")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("el mes rechazado no debió crearse: %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	// Archivo demasiado grande: 413.
	big := make([]byte, maxImportBytes+1)
	resp = multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf}, "archivo", "grande.xlsx", big)
	page = body(t, resp)

	if resp.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(page, "20 MB") {
		t.Errorf("un archivo enorme debía ser 413 con mensaje: %d %q", resp.StatusCode, page)
	}

	if after := tempImports(t); len(after) != len(before) {
		t.Errorf("quedaron archivos temporales sin borrar: antes %v, después %v", before, after)
	}
}

func TestLogsOnlyMethodPathAndStatus(t *testing.T) {
	var log bytes.Buffer

	db, err := store.Open(filepath.Join(t.TempDir(), "datos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	seedIdentity(t, db)

	server, err := New(Config{Store: db, Code: testCode, Log: &log})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

	client := newClient(t)
	login(t, client, ts)

	resp := get(t, client, ts.URL+"/?codigo="+testCode+"&secreto=123")
	_ = resp.Body.Close()

	resp = get(t, client, ts.URL+"/meses/2026-11")
	_ = resp.Body.Close()

	out := log.String()
	if strings.Contains(out, "secreto") || strings.Contains(out, "codigo") {
		t.Errorf("el registro no debe llevar la query: %q", out)
	}

	if !regexp.MustCompile(`(?m)^GET / 30[23]$`).MatchString(out) || !regexp.MustCompile(`(?m)^GET /meses/2026-11 404$`).MatchString(out) {
		t.Errorf("el registro debe ser método, ruta y estado: %q", out)
	}
}

func TestRandomCodeHasEightDigits(t *testing.T) {
	code, err := randomCode()
	if err != nil {
		t.Fatal(err)
	}

	if !regexp.MustCompile(`^\d{8}$`).MatchString(code) {
		t.Errorf("el código de acceso debe tener ocho dígitos: %q", code)
	}
}

func TestCodeBruteForceIsThrottled(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "datos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	server, err := New(Config{Store: db, Code: testCode, Log: io.Discard, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	// En la prueba, el freno entra antes y duerme menos.
	server.failLimit = 3
	server.failSleep = 200 * time.Millisecond

	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

	client := newClient(t)

	start := time.Now()
	for i := 0; i < 3; i++ {
		resp := postForm(t, client, ts, "/acceso", ts.URL, map[string]string{"codigo": "00000000"})
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("código equivocado: %d", resp.StatusCode)
		}
	}

	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Errorf("los primeros fallos no deben dormir: %v", elapsed)
	}

	// Pasado el límite, el intento duerme antes de responder.
	start = time.Now()
	resp := postForm(t, client, ts, "/acceso", ts.URL, map[string]string{"codigo": "00000000"})
	_ = resp.Body.Close()

	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Errorf("pasado el límite de fallos debía frenar: %v", elapsed)
	}
}

func TestSessionExpires(t *testing.T) {
	server, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	// Se caducan las sesiones a mano para no esperar 12 horas.
	server.mu.Lock()

	for _, sess := range server.sessions {
		sess.created = time.Now().Add(-13 * time.Hour)
	}

	server.mu.Unlock()

	resp := get(t, client, ts.URL+"/")
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Fatalf("una sesión caducada debía mandar a /acceso: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestContabilidadOpeningAndExactAmounts(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/meses/2026-11/contabilidad"))
	for _, want := range []string{"Contabilidad de noviembre de 2026", "Saldo de apertura", "Reporte", "Asientos", `name="csrf"`} {
		if !strings.Contains(page, want) {
			t.Errorf("la contabilidad debía contener %q:\n%s", want, page)
		}
	}

	csrf := csrfOf(t, client, ts, "/meses/2026-11/contabilidad")
	resp := postForm(t, client, ts, "/meses/2026-11/contabilidad/apertura", ts.URL, map[string]string{"ves": "1"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("guardar apertura sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	resp = postForm(t, client, ts, "/meses/2026-11/contabilidad/apertura", "http://otro.example", map[string]string{"csrf": csrf, "ves": "1"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("guardar apertura con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	resp = postForm(t, client, ts, "/meses/2026-11/contabilidad/apertura", ts.URL, map[string]string{
		"csrf": csrf, "ves": "1.234,56", "usd": "12,3", "cop": "1234,56",
	})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/meses/2026-11/contabilidad" {
		t.Fatalf("guardar la apertura debía usar PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	page = body(t, get(t, client, ts.URL+"/meses/2026-11/contabilidad"))
	for _, want := range []string{"Apertura guardada", "1.234,56", "12,30", "1.234,56", "Ingresos", "Egresos", "Cierre"} {
		if !strings.Contains(page, want) {
			t.Errorf("la contabilidad debía mostrar %q:\n%s", want, page)
		}
	}

	csrf = csrfOf(t, client, ts, "/meses/2026-11/contabilidad")
	resp = postForm(t, client, ts, "/meses/2026-11/contabilidad/apertura", ts.URL, map[string]string{
		"csrf": csrf, "ves": "1.234,567", "usd": "texto", "cop": "-1",
	})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("una apertura inválida debía volver por PRG: %d", resp.StatusCode)
	}

	page = body(t, get(t, client, ts.URL+"/meses/2026-11/contabilidad"))
	if !strings.Contains(page, "monto inválido") || !strings.Contains(page, "1.234,56") {
		t.Errorf("debía avisar el rechazo y conservar la apertura anterior:\n%s", page)
	}
}

func TestAsientosValidInvalidAndAccountSelector(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/meses/2026-11/asientos"))
	for _, want := range []string{"Asientos de noviembre de 2026", `value="I-101"`, `value="E-142"`, "Registrar asiento", "Contabilidad"} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla de asientos debía contener %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `value="I-100"`) {
		t.Errorf("la apertura I-100 no debe aparecer como cuenta asentable:\n%s", page)
	}

	csrf := csrfOf(t, client, ts, "/meses/2026-11/asientos")
	resp := postForm(t, client, ts, "/meses/2026-11/asientos", ts.URL, map[string]string{
		"csrf": csrf, "fecha": "2026-11-05", "cuenta": "E-126", "concepto": "Pago de prueba", "referencia": "TR-7",
		"ves": "1.234,56", "usd": "2,5", "cop": "1234,56",
	})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/meses/2026-11/asientos" {
		t.Fatalf("registrar debía usar PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	postings, err := db.Postings("2026-11")
	if err != nil || len(postings) != 1 {
		t.Fatalf("debía guardar un asiento: %+v %v", postings, err)
	}
	if postings[0].Amount.VES.Cmp(big.NewRat(123456, 100)) != 0 || postings[0].Amount.USD.Cmp(big.NewRat(5, 2)) != 0 {
		t.Fatalf("los montos debían conservarse exactos: %+v", postings[0].Amount)
	}

	page = body(t, get(t, client, ts.URL+"/meses/2026-11/asientos"))
	for _, want := range []string{"Asiento registrado", "Pago de prueba", "TR-7", "1.234,56", "2,50", "Anular"} {
		if !strings.Contains(page, want) {
			t.Errorf("el asiento debía mostrar %q:\n%s", want, page)
		}
	}

	for _, invalid := range []map[string]string{
		{"fecha": "2026-10-31", "cuenta": "E-126", "ves": "1"},
		{"fecha": "2026-11-31", "cuenta": "E-126", "ves": "1"},
		{"cuenta": "I-100", "ves": "1"},
		{"cuenta": "E-126", "ves": "1,234"},
		{"cuenta": "E-126", "ves": "texto"},
	} {
		invalid["csrf"] = csrfOf(t, client, ts, "/meses/2026-11/asientos")
		resp = postForm(t, client, ts, "/meses/2026-11/asientos", ts.URL, invalid)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther {
			t.Errorf("un asiento inválido debía volver por PRG: %d", resp.StatusCode)
		}
	}

	postings, err = db.Postings("2026-11")
	if err != nil || len(postings) != 1 {
		t.Fatalf("los rechazos no debían cambiar los asientos: %+v %v", postings, err)
	}
}

func TestBookMonthAccountingAndPostingsAreReadOnly(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	for _, path := range []string{"/meses/2026-10/contabilidad", "/meses/2026-10/asientos"} {
		page := body(t, get(t, client, ts.URL+path))
		if !strings.Contains(page, "Este mes viene del libro: es historial y no recibe asientos nuevos") {
			t.Errorf("%s debía explicar el modo historial:\n%s", path, page)
		}
		if strings.Contains(page, "<form") {
			t.Errorf("%s no debía mostrar formularios de mutación:\n%s", path, page)
		}
	}
}

func TestAsientosCSRFOriginAndUnpostConfirmation(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	path := "/meses/2026-11/asientos"
	resp := postForm(t, client, ts, path, ts.URL, map[string]string{"cuenta": "E-126", "ves": "1"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("asentar sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	csrf := csrfOf(t, client, ts, path)
	resp = postForm(t, client, ts, path, "http://otro.example", map[string]string{"csrf": csrf, "cuenta": "E-126", "ves": "1"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("asentar con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	resp = postForm(t, client, ts, path, ts.URL, map[string]string{"csrf": csrf, "cuenta": "E-126", "ves": "1"})
	_ = resp.Body.Close()
	postings, err := db.Postings("2026-11")
	if err != nil || len(postings) != 1 {
		t.Fatalf("preparar asiento: %+v %v", postings, err)
	}

	confirm := path + "/" + fmt.Sprint(postings[0].ID) + "/anular"
	page := body(t, get(t, client, ts.URL+confirm))
	for _, want := range []string{"Confirmar anulación", "E-126", "Esta acción quita el asiento"} {
		if !strings.Contains(page, want) {
			t.Errorf("la confirmación debía contener %q:\n%s", want, page)
		}
	}
	if len(mustPostings(t, db, "2026-11")) != 1 {
		t.Fatal("ver la confirmación no debía anular")
	}

	resp = postForm(t, client, ts, confirm, ts.URL, map[string]string{})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(mustPostings(t, db, "2026-11")) != 1 {
		t.Fatalf("anular sin CSRF debía ser 403 y conservar el asiento: %d", resp.StatusCode)
	}

	csrf = csrfOf(t, client, ts, confirm)
	resp = postForm(t, client, ts, confirm, "http://otro.example", map[string]string{"csrf": csrf})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(mustPostings(t, db, "2026-11")) != 1 {
		t.Fatalf("anular con Origin ajeno debía ser 403 y conservar el asiento: %d", resp.StatusCode)
	}

	resp = postForm(t, client, ts, confirm, ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != path {
		t.Fatalf("anular debía usar PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatal("el asiento confirmado debía quedar anulado")
	}
	page = body(t, get(t, client, ts.URL+path))
	if !strings.Contains(page, "Asiento anulado") {
		t.Errorf("debía mostrar el aviso de anulación:\n%s", page)
	}
}

func TestFormErrorsAreShownBesideEveryInvalidField(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	assertFieldError := func(postPath, getPath string, values map[string]string, fields ...string) {
		path := getPath
		csrf := csrfOf(t, client, ts, getPath)
		values["csrf"] = csrf
		resp := postForm(t, client, ts, postPath, ts.URL, values)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("%s inválido: esperaba PRG, obtuvo %d", path, resp.StatusCode)
		}
		if location := resp.Header.Get("Location"); location != getPath {
			t.Fatalf("%s inválido: redirigió a %s y se esperaba %s", path, location, getPath)
		}
		_ = resp.Body.Close()

		page := body(t, get(t, client, ts.URL+path))
		for _, field := range fields {
			if !strings.Contains(page, `id="`+field+`"`) && !strings.Contains(page, `id="`+field+`-`) {
				t.Fatalf("%s no muestra el campo %s con su error:\n%s", path, field, page)
			}
			if !strings.Contains(page, `aria-invalid="true"`) || !strings.Contains(page, `aria-describedby="error-`) {
				t.Fatalf("%s no vincula los errores de campo:\n%s", path, page)
			}
		}
		if !strings.Contains(page, "Escriba, por ejemplo") && !strings.Contains(page, "Revise este campo") {
			t.Fatalf("%s no explica el formato esperado:\n%s", path, page)
		}
	}

	assertFieldError("/meses/2026-11/asientos", "/meses/2026-11/asientos", map[string]string{
		"cuenta": "E-121", "ves": "abc", "usd": "12,345", "cop": "",
	}, "error-ves", "error-usd")
	assertFieldError("/meses/2026-11/contabilidad/apertura", "/meses/2026-11/contabilidad", map[string]string{
		"ves": "abc", "usd": "", "cop": "12,345",
	}, "error-ves", "error-cop")
	assertFieldError("/deduccion-especial", "/deduccion-especial", map[string]string{
		"desde": "no", "hasta": "", "porcentaje": "abc", "motivo": "corto",
	}, "error-desde", "error-porcentaje", "error-motivo", "error-niveles")
	assertFieldError("/meses/2026-11/convencion", "/meses/2026-11", map[string]string{"convencion": "invalida"}, "error-convencion")

	resp := multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrfOf(t, client, ts, "/importar")}, "", "", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("importación sin archivo: esperaba PRG, obtuvo %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	page := body(t, get(t, client, ts.URL+"/importar"))
	if !strings.Contains(page, `id="error-archivo"`) || !strings.Contains(page, `aria-describedby="error-archivo"`) {
		t.Fatalf("la importación no muestra el error junto al archivo:\n%s", page)
	}
}

func TestCadenaShowsMonthsBalancesAndProminentBreaks(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "cadena.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	book := &legacy.Book{
		Year: 2026,
		Months: []legacy.MonthConfig{
			{Month: "2026-01", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}},
			{Month: "2026-02", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}},
		},
		Ledger: []legacy.LedgerRow{
			{Month: "2026-01", Kind: "INGRESO", Code: "I-100", VES: "100", USD: "10", COP: "500", BalVES: "118", BalUSD: "17.26", BalCOP: "1000"},
			{Month: "2026-01", Kind: "INGRESO", Code: "I-101", VES: "50", USD: "10", COP: "1000", BalVES: "118", BalUSD: "17.26", BalCOP: "1000"},
			{Month: "2026-01", Kind: "EGRESO", Code: "E-121", VES: "32", USD: "2.74", COP: "500", BalVES: "118", BalUSD: "17.26", BalCOP: "1000"},
			{Month: "2026-02", Kind: "INGRESO", Code: "I-100", VES: "118", USD: "17.26", COP: "900", BalVES: "118", BalUSD: "17.26", BalCOP: "5000"},
		},
	}
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/cadena"))
	for _, want := range []string{
		"Cadena de saldos", "enero de 2026", "febrero de 2026", "Apertura", "Cierre calculado",
		"Rupturas encontradas", "Pesos (COP)", "Esperado", "Encontrado", "Diferencia", "4.100,00",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("la cadena debía contener %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, ">2026-02<") {
		t.Errorf("la cadena no debía mostrar el mes ISO al usuario:\n%s", page)
	}
}

func TestEnviosPreviewConfirmationSecurityAndDoubleSubmission(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	path := "/meses/2026-11/envios"
	page := body(t, get(t, client, ts.URL+path+"?moneda=cop"))
	for _, want := range []string{
		"Envíos de noviembre de 2026", "Envíos", `value="cop" selected`, "Sugerido en bolívares", "A pagar", "Pesos (COP)",
		"562,50", "1.212,50", "8.100,00", "Revisar y confirmar",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("la vista previa de envíos debía contener %q:\n%s", want, page)
		}
	}
	if len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatal("ver la vista previa no debía crear asientos")
	}

	confirmPath := path + "/confirmar?moneda=cop"
	page = body(t, get(t, client, ts.URL+confirmPath))
	for _, want := range []string{"Confirmar envíos", "Esta acción registrará", "Pesos (COP)", `name="csrf"`, `name="moneda" value="cop"`, `name="confirmar" value="si"`} {
		if !strings.Contains(page, want) {
			t.Errorf("la confirmación debía contener %q:\n%s", want, page)
		}
	}
	if len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatal("ver la confirmación no debía crear asientos")
	}

	resp := postForm(t, client, ts, path, ts.URL, map[string]string{"moneda": "cop"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatalf("asentar sin CSRF debía ser 403 y no escribir: %d", resp.StatusCode)
	}

	csrf := csrfOf(t, client, ts, confirmPath)
	resp = postForm(t, client, ts, path, ts.URL, map[string]string{"csrf": csrf, "moneda": "cop"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatalf("asentar sin confirmación explícita debía volver por PRG y no escribir: %d", resp.StatusCode)
	}

	resp = postForm(t, client, ts, path, "http://otro.example", map[string]string{"csrf": csrf, "moneda": "cop", "confirmar": "si"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(mustPostings(t, db, "2026-11")) != 0 {
		t.Fatalf("asentar con Origin ajeno debía ser 403 y no escribir: %d", resp.StatusCode)
	}

	form := map[string]string{"csrf": csrf, "moneda": "cop", "confirmar": "si"}
	resp = postForm(t, client, ts, path, ts.URL, form)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != path+"?moneda=cop" {
		t.Fatalf("asentar envíos debía usar PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	firstCount := len(mustPostings(t, db, "2026-11"))
	if firstCount == 0 {
		t.Fatal("la confirmación debía crear los asientos sugeridos")
	}

	resp = postForm(t, client, ts, path, ts.URL, form)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != path+"?moneda=cop" {
		t.Fatalf("el reenvío debía volver por PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if got := len(mustPostings(t, db, "2026-11")); got != firstCount {
		t.Fatalf("el reenvío no debía duplicar asientos: antes %d, después %d", firstCount, got)
	}

	page = body(t, get(t, client, ts.URL+path+"?moneda=cop"))
	if !strings.Contains(page, store.ErrAlreadyRemitted.Error()+": 2026-11") {
		t.Errorf("el error exacto del almacén debía mostrarse:\n%s", page)
	}
}

func TestEmergenciaDeclarationValidInvalidAndHistory(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "emergencia.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	_, ts := newServer(t, db)
	client := newClient(t)

	resp := get(t, client, ts.URL+"/deduccion-especial")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Fatalf("la emergencia debía requerir sesión: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	login(t, client, ts)
	page := body(t, get(t, client, ts.URL+"/deduccion-especial"))
	for _, want := range []string{"Deducción especial", "Declarar una deducción especial", `name="nombre"`, `name="desde"`, `name="hasta"`, `name="porcentaje"`, `name="nivel_sector"`, `name="nivel_distrito"`, `name="nivel_region"`, `name="motivo"`, `name="csrf"`} {
		if !strings.Contains(page, want) {
			t.Errorf("la página de emergencia debía contener %q:\n%s", want, page)
		}
	}

	csrf := csrfOf(t, client, ts, "/deduccion-especial")
	resp = postForm(t, client, ts, "/deduccion-especial", ts.URL, map[string]string{
		"csrf": csrf, "desde": "2027-01", "hasta": "2027-03", "porcentaje": "50",
		"nivel_sector": "sector", "nivel_distrito": "district", "nivel_region": "region",
		"motivo": "Pasivos pendientes de la administración anterior",
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/deduccion-especial" {
		t.Fatalf("declarar debía usar PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	records, err := db.Emergencies()
	if err != nil || len(records) != 1 {
		t.Fatalf("debía guardar una emergencia: %+v %v", records, err)
	}
	if records[0].Emergency.From != "2027-01" || records[0].Emergency.To != "2027-03" || len(records[0].Emergency.Levels) != 3 {
		t.Fatalf("la emergencia guardada no coincide con el formulario: %+v", records[0])
	}

	page = body(t, get(t, client, ts.URL+"/deduccion-especial"))
	for _, want := range []string{"Deducción especial declarada", "enero a marzo de 2027", "50 %", "Sector", "Distrito", "Región", "Vigente", "Pasivos pendientes de la administración anterior", "Revocar"} {
		if !strings.Contains(page, want) {
			t.Errorf("el historial debía contener %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, ">2027-01<") || strings.Contains(page, "2027-01 a 2027-03") {
		t.Errorf("el rango no debía mostrarse en ISO:\n%s", page)
	}

	csrf = csrfOf(t, client, ts, "/deduccion-especial")
	resp = postForm(t, client, ts, "/deduccion-especial", ts.URL, map[string]string{
		"csrf": csrf, "desde": "2027-04", "hasta": "2027-05", "porcentaje": "0",
		"nivel_sector": "sector", "motivo": "Motivo suficientemente largo",
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/deduccion-especial" {
		t.Fatalf("una declaración inválida debía volver por PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	page = body(t, get(t, client, ts.URL+"/deduccion-especial"))
	if !strings.Contains(page, "el porcentaje de la deducción especial debe ser mayor que 0 y no pasar de 100") {
		t.Errorf("debía conservar el error exacto del almacén:\n%s", page)
	}
	if records, err = db.Emergencies(); err != nil || len(records) != 1 {
		t.Fatalf("el rechazo no debía cambiar el historial: %+v %v", records, err)
	}
}

func TestEmergenciaCSRFOriginRevocationConfirmationAndHistory(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "emergencia-seguridad.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	id, err := db.DeclareEmergency(engine.Emergency{
		From: "2027-01", To: "2027-03", Percent: big.NewRat(25, 1), Levels: []engine.Level{engine.LevelDistrict},
	}, "Pasivos pendientes de la administración anterior")
	if err != nil {
		t.Fatal(err)
	}

	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	resp := postForm(t, client, ts, "/deduccion-especial", ts.URL, map[string]string{
		"desde": "2027-04", "hasta": "2027-05", "porcentaje": "20", "nivel_sector": "sector", "motivo": "Motivo suficientemente largo",
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("declarar sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	csrf := csrfOf(t, client, ts, "/deduccion-especial")
	resp = postForm(t, client, ts, "/deduccion-especial", "http://otro.example", map[string]string{
		"csrf": csrf, "desde": "2027-04", "hasta": "2027-05", "porcentaje": "20", "nivel_sector": "sector", "motivo": "Motivo suficientemente largo",
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("declarar con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	confirmPath := fmt.Sprintf("/deduccion-especial/%d/revocar", id)
	page := body(t, get(t, client, ts.URL+confirmPath))
	for _, want := range []string{"Confirmar revocación", "enero a marzo de 2027", "25 %", "Distrito", `name="motivo"`, `name="csrf"`, "Esta acción conserva la deducción especial en el historial"} {
		if !strings.Contains(page, want) {
			t.Errorf("la confirmación debía contener %q:\n%s", want, page)
		}
	}
	if records, err := db.Emergencies(); err != nil || records[0].Revoked {
		t.Fatalf("ver la confirmación no debía revocar: %+v %v", records, err)
	}

	resp = postForm(t, client, ts, confirmPath, ts.URL, map[string]string{"motivo": "La situación económica ya fue atendida"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("revocar sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	csrf = csrfOf(t, client, ts, confirmPath)
	resp = postForm(t, client, ts, confirmPath, "http://otro.example", map[string]string{"csrf": csrf, "motivo": "La situación económica ya fue atendida"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("revocar con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	resp = postForm(t, client, ts, confirmPath, ts.URL, map[string]string{"csrf": csrf, "motivo": "corto"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != confirmPath {
		t.Fatalf("una revocación inválida debía volver a la confirmación por PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	page = body(t, get(t, client, ts.URL+confirmPath))
	if !strings.Contains(page, "el motivo debe tener entre 10 y 255 caracteres") {
		t.Errorf("debía conservar el error exacto del almacén:\n%s", page)
	}
	if records, err := db.Emergencies(); err != nil || records[0].Revoked {
		t.Fatalf("la revocación rechazada no debía cambiar el historial: %+v %v", records, err)
	}

	resp = postForm(t, client, ts, confirmPath, ts.URL, map[string]string{"csrf": csrf, "motivo": "La situación económica ya fue atendida"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/deduccion-especial" {
		t.Fatalf("revocar debía usar PRG: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	if _, err := db.DeclareEmergency(engine.Emergency{
		From: "2027-04", To: "2027-06", Percent: big.NewRat(10, 1), Levels: []engine.Level{engine.LevelSector},
	}, "Nueva situación económica declarada"); err != nil {
		t.Fatal(err)
	}

	page = body(t, get(t, client, ts.URL+"/deduccion-especial"))
	for _, want := range []string{"Deducción especial revocada", "Revocada", "Vigente", "La situación económica ya fue atendida", "abril a junio de 2027"} {
		if !strings.Contains(page, want) {
			t.Errorf("el historial debía contener %q:\n%s", want, page)
		}
	}
}

func mustPostings(t *testing.T, db *store.Store, month string) []store.Posting {
	t.Helper()
	postings, err := db.Postings(month)
	if err != nil {
		t.Fatal(err)
	}
	return postings
}

// TestError500DoesNotLeakInternalDetails fuerza un error interno y afirma que el navegador solo
// ve el mensaje genérico con un identificador de incidente: nunca la palabra "sql", ni rutas del
// sistema, ni el texto del error original. El detalle completo va al registro del servidor.
func TestError500DoesNotLeakInternalDetails(t *testing.T) {
	var log bytes.Buffer

	db := seedDB(t)
	server, err := New(Config{Store: db, Code: testCode, Log: &log, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	// Detalle interno que nunca debe llegar al navegador.
	originalError := "sql: open /ruta/privada/datos.sqlite: no such file or directory"

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/meses/2026-11/contabilidad", nil)

	server.renderError(rec, req, http.StatusInternalServerError, originalError)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("renderError debía responder 500, obtuvo %d", rec.Code)
	}

	body := rec.Body.String()

	if strings.Contains(body, "sql") {
		t.Errorf("el navegador no debe ver la palabra 'sql': %q", body)
	}
	if strings.Contains(body, "/ruta/privada/datos.sqlite") {
		t.Errorf("el navegador no debe ver rutas del sistema: %q", body)
	}
	if strings.Contains(body, originalError) {
		t.Errorf("el navegador no debe ver el texto del error original: %q", body)
	}

	if !strings.Contains(body, "No se pudo completar la operación") {
		t.Errorf("debería mostrar el mensaje genérico: %q", body)
	}

	logOut := log.String()
	if !strings.Contains(logOut, "INCIDENTE") {
		t.Errorf("el registro debería anotar el incidente: %q", logOut)
	}
	if !strings.Contains(logOut, originalError) {
		t.Errorf("el registro debería contener el detalle original: %q", logOut)
	}
	if !strings.Contains(logOut, "/meses/2026-11/contabilidad") {
		t.Errorf("el registro debería contener la ruta: %q", logOut)
	}
}

func TestPrimerArranqueLlevaALaBienvenidaYGuardaLaIdentidad(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "nuevo.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	server, err := New(Config{Store: db, Code: testCode, Log: io.Discard, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)

	client := newClient(t)
	loginSinVerificarInicio(t, client, ts)

	// Sin identidad todo lleva a la bienvenida (menos copias y salir).
	for _, path := range []string{"/", "/importar", "/fondos", "/deduccion-especial", "/meses/2026-11"} {
		resp := get(t, client, ts.URL+path)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/identidad" {
			t.Errorf("%s debía llevar a /identidad: %d %s", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}

	for _, path := range []string{"/copias", "/salir"} {
		resp := get(t, client, ts.URL+path)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s debía abrir sin identidad: %d", path, resp.StatusCode)
		}
	}

	page := body(t, get(t, client, ts.URL+"/identidad"))
	for _, want := range []string{"Bienvenido a SAFIPUV", `name="region"`, `name="distrito"`, `name="sector"`, `name="nombres"`, `name="apellidos"`, `name="cedula"`, "CAPITAL CENTRO 1"} {
		if !strings.Contains(page, want) {
			t.Errorf("la bienvenida debía contener %q", want)
		}
	}

	// Errores: todos a la vez, junto a cada campo, y se conserva lo escrito.
	csrf := csrfOf(t, client, ts, "/identidad")
	resp := postForm(t, client, ts, "/identidad", ts.URL, map[string]string{"csrf": csrf, "nombres": "Ana", "apellidos": "", "nacionalidad": "V", "cedula": "12ab", "sector": ""})

	invalid := body(t, resp)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("datos inválidos debían dar 422: %d", resp.StatusCode)
	}

	for _, want := range []string{"Escriba los apellidos", "La cédula debe tener", "Elija el sector", `aria-invalid="true"`, `value="ANA"`} {
		if !strings.Contains(invalid, want) {
			t.Errorf("faltó %q en los errores", want)
		}
	}

	// Un sector inventado se rechaza aunque el formulario lo envíe.
	resp = postForm(t, client, ts, "/identidad", ts.URL, map[string]string{"csrf": csrf, "nombres": "Ana", "apellidos": "Pérez", "nacionalidad": "V", "cedula": "12345678", "sector": "no_existe"})
	if text := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(text, "Ese sector no existe") {
		t.Fatalf("un sector inventado debía rechazarse: %d", resp.StatusCode)
	}

	// Sin CSRF u Origin propio, nada se guarda.
	resp = postForm(t, client, ts, "/identidad", "http://otro.example", map[string]string{"csrf": csrf, "nombres": "Ana", "apellidos": "Pérez", "nacionalidad": "V", "cedula": "12345678", "sector": "capital_centro_1"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("un origen ajeno debía rechazarse: %d", resp.StatusCode)
	}

	if _, ok, _ := db.Identity(); ok {
		t.Fatal("nada debía guardarse todavía")
	}

	resp = postForm(t, client, ts, "/identidad", ts.URL, map[string]string{"csrf": csrf, "nombres": "ana maría", "apellidos": "Pérez", "nacionalidad": "V", "cedula": "12.345.678", "sector": "capital_centro_1"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("guardar debía volver al inicio: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	home := body(t, get(t, client, ts.URL+"/"))
	for _, want := range []string{"ANA MARÍA PÉREZ", "CAPITAL CENTRO 1", "CAPITAL CENTRO, CAPITAL", "Todos los derechos reservados", "Pablo José Ascanio", "Versión de compilación", "Cargar reporte"} {
		if !strings.Contains(home, want) {
			t.Errorf("el inicio debía mostrar %q", want)
		}
	}

	if strings.Contains(home, "prefers-color-scheme") {
		t.Error("no debe haber modo oscuro")
	}
}

func TestHojaDeEstilosEsSoloModoClaro(t *testing.T) {
	data, err := staticFS.ReadFile("static/css/style.css")
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(data), "prefers-color-scheme") || !strings.Contains(string(data), "color-scheme: light") {
		t.Fatal("la hoja de estilos debe ser solo de modo claro")
	}
}

func TestElLogoSeSirveComoImagen(t *testing.T) {
	_, ts := newServer(t, seedDB(t))

	resp := get(t, newClient(t), ts.URL+"/static/img/logo.svg")
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("el logo debía servirse como SVG: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

// Los navegadores reales pueden mandar «Origin: null» en un formulario del mismo servidor; el POST legítimo debe
// pasar (con Sec-Fetch-Site: same-origin) y uno de otro sitio no.
func TestPostAceptaOrigenNuloSoloSiElNavegadorDiceMismoOrigen(t *testing.T) {
	_, ts := newServer(t, seedDB(t))
	client := newClient(t)
	login(t, client, ts)

	csrf := csrfOf(t, client, ts, "/identidad")
	form := url.Values{"csrf": {csrf}, "nombres": {"Ana"}, "apellidos": {"Pérez"}, "nacionalidad": {"V"}, "cedula": {"12345678"}, "sector": {"capital_centro_1"}}

	post := func(origin, site string) int {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/identidad", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		if origin != "" {
			req.Header.Set("Origin", origin)
		}

		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}

		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		return resp.StatusCode
	}

	for _, c := range []struct {
		name, origin, site string
		want               int
	}{
		{"origen nulo del mismo sitio", "null", "same-origin", http.StatusSeeOther},
		{"sin origen del mismo sitio", "", "same-origin", http.StatusSeeOther},
		{"origen nulo de otro sitio", "null", "cross-site", http.StatusForbidden},
		{"origen nulo sin Sec-Fetch-Site", "null", "", http.StatusForbidden},
		{"origen ajeno aunque diga mismo sitio", "http://otro.example", "same-origin", http.StatusForbidden},
	} {
		if got := post(c.origin, c.site); got != c.want {
			t.Errorf("%s: esperaba %d y fue %d", c.name, c.want, got)
		}
	}
}
