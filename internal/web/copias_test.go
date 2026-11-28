package web

import (
	"database/sql"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// servidorConDB crea un servidor con una base que tiene un solo mes 2026-10 (Nación), un cliente
// con sesión iniciada y el servidor HTTP. Base y copias comparten el mismo directorio temporal
// de la prueba, para que nada toque el directorio real del usuario.
func servidorConDB(t *testing.T) (*Server, *http.Client, *httptest.Server) {
	t.Helper()

	dir := t.TempDir()
	db := nuevoDBConMes(t, dir)

	server, ts := newServer(t, db)
	server.copiesDir = dir // las copias viven junto a la base en este entorno de prueba

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	login(t, client, ts)

	return server, client, ts
}

// nuevoDBConMes crea una base con un solo mes 2026-10 en convención Nación dentro de dir.
func nuevoDBConMes(t *testing.T, dir string) *store.Store {
	t.Helper()

	dbPath := filepath.Join(dir, "datos.sqlite")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.ImportBook(&legacy.Book{
		Year:   2026,
		Months: []legacy.MonthConfig{{Month: "2026-10", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}},
		Entries: []legacy.Entry{
			{Month: "2026-10", Church: "A", Pastor: "UNO", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "ves", Amount: "1000"},
			{Month: "2026-10", Church: "A", Pastor: "UNO", Original: "CONVENCION REG.", Key: engine.Convencion, Currency: "ves", Amount: "100"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return db
}

func contarCopias(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "datos-") && strings.HasSuffix(e.Name(), ".sqlite") {
			n++
		}
	}
	return n
}

func TestBackupVacuumIntoAndPruneTo10(t *testing.T) {
	dir := t.TempDir()
	db := nuevoDBConMes(t, dir)

	for i := 0; i < 12; i++ {
		if _, err := crearCopiaDeSeguridad(db, dir); err != nil {
			t.Fatalf("copia %d falló: %v", i, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var copias []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "datos-") && strings.HasSuffix(e.Name(), ".sqlite") {
			copias = append(copias, e.Name())
		}
	}

	if len(copias) != maxCopias {
		t.Fatalf("deberían quedar %d copias, quedaron %d: %v", maxCopias, len(copias), copias)
	}

	// Cada copia debe ser una base de SAFIPUV válida (producto de VACUUM INTO).
	for _, nombre := range copias {
		if err := store.ValidarBaseSAFIPUV(filepath.Join(dir, nombre)); err != nil {
			t.Errorf("%s no es una copia válida: %v", nombre, err)
		}
	}
}

func TestRestoreRejectsInvalidDatabase(t *testing.T) {
	server, client, ts := servidorConDB(t)
	dir := server.copiesDir

	// 1) Un archivo que no es SQLite.
	noSqlite := filepath.Join(dir, "datos-20260101-000000-noesqlite.sqlite")
	if err := os.WriteFile(noSqlite, []byte("esto no es una base de datos"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2) Una SQLite con encabezado válido pero versión de esquema ajena (no es de SAFIPUV).
	otraVersion := filepath.Join(dir, "datos-20260102-000000-otraversion.sqlite")
	odb, err := sql.Open("sqlite", otraVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := odb.Exec("PRAGMA user_version = 99"); err != nil {
		odb.Close()
		t.Fatal(err)
	}
	if _, err := odb.Exec("CREATE TABLE months (month TEXT PRIMARY KEY)"); err != nil {
		odb.Close()
		t.Fatal(err)
	}
	odb.Close()

	envio := func(copia string) *http.Response {
		csrf := csrfOf(t, client, ts, "/copias")
		return postForm(t, client, ts, "/copias/restaurar", ts.URL, map[string]string{
			"csrf": csrf, "copia": copia,
		})
	}

	for _, copia := range []string{"datos-20260101-000000-noesqlite.sqlite", "datos-20260102-000000-otraversion.sqlite"} {
		resp := envio(copia)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/copias" {
			t.Errorf("restaurar %s debía rechazar y volver a /copias, obtuvo %d %s", copia, resp.StatusCode, resp.Header.Get("Location"))
		}
	}

	// La base original no se modificó: 2026-10 sigue accesible y en Nación.
	resp := get(t, client, ts.URL+"/meses/2026-10")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("la base original debió conservarse tras los rechazos: %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	page := body(t, get(t, client, ts.URL+"/meses/2026-10"))
	if !strings.Contains(page, `value="nation" selected`) {
		t.Errorf("la convención original debía seguir siendo Nacional:\n%s", page)
	}
}

func TestRestoreKeepsPreviousCopy(t *testing.T) {
	server, client, ts := servidorConDB(t)
	dir := server.copiesDir
	db := server.cfg.Store

	// Primera copia: estado Nación.
	copiaAntes, err := crearCopiaDeSeguridad(db, dir)
	if err != nil {
		t.Fatal(err)
	}

	// Cambio de estado: Región.
	if err := app.SetConvention(db, "2026-10", string(engine.LevelRegion)); err != nil {
		t.Fatal(err)
	}

	// Segunda copia: estado Región.
	if _, err := crearCopiaDeSeguridad(db, dir); err != nil {
		t.Fatal(err)
	}

	antes := contarCopias(t, dir)

	// Restaurar la primera copia (Nación). Antes de reemplazar se guarda una copia del estado
	// actual (Región), por lo que debe aparecer una copia nueva.
	csrf := csrfOf(t, client, ts, "/copias")
	resp := postForm(t, client, ts, "/copias/restaurar", ts.URL, map[string]string{"csrf": csrf, "copia": copiaAntes})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/copias" {
		t.Fatalf("la restauración debió usar PRG a /copias: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Después de restaurar, el estado vuelve a Nacional.
	page := body(t, get(t, client, ts.URL+"/meses/2026-10"))
	if !strings.Contains(page, `value="nation" selected`) {
		t.Errorf("tras restaurar la copia antigua, la convención debía ser Nacional:\n%s", page)
	}
	if strings.Contains(page, `value="region" selected`) {
		t.Error("la convención no debía seguir siendo Región tras restaurar")
	}

	// Debe haberse guardado una copia del estado previo (Región) antes de reemplazar.
	despues := contarCopias(t, dir)
	if despues <= antes {
		t.Errorf("antes de restaurar se debió guardar una copia del estado actual: antes %d, después %d", antes, despues)
	}
}

func TestWelcomeScreenEmptyDatabase(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "vacia.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	server, ts := newServer(t, db)
	server.copiesDir = dir

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/"))
	if !strings.Contains(page, "Aún no hay meses. Importe el primero.") {
		t.Errorf("el inicio vacío debía mostrar el mensaje de bienvenida:\n%s", page)
	}
	if !strings.Contains(page, `href="/importar"`) {
		t.Errorf("el inicio vacío debía tener un enlace a /importar:\n%s", page)
	}
}

func TestCopiasListadoYRestaurar(t *testing.T) {
	server, client, ts := servidorConDB(t)
	dir := server.copiesDir
	db := server.cfg.Store

	copia, err := crearCopiaDeSeguridad(db, dir)
	if err != nil {
		t.Fatal(err)
	}

	page := body(t, get(t, client, ts.URL+"/copias"))
	if !strings.Contains(page, copia) {
		t.Errorf("el listado de copias debía mostrar el archivo %q:\n%s", copia, page)
	}

	csrf := csrfOf(t, client, ts, "/copias")
	resp := postForm(t, client, ts, "/copias/restaurar", ts.URL, map[string]string{"csrf": csrf, "copia": copia})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/copias" {
		t.Fatalf("restaurar debía redirigir a /copias: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestCopiasRequierenSesion(t *testing.T) {
	db := seedMesNacion(t)
	server, ts := newServer(t, db)
	server.copiesDir = t.TempDir()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	resp := get(t, client, ts.URL+"/copias")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Errorf("GET /copias sin sesión debía redirigir a /acceso: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	resp = postForm(t, client, ts, "/copias/restaurar", ts.URL, map[string]string{"copia": "x.sqlite"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Errorf("POST /copias/restaurar sin sesión debía redirigir a /acceso: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestCopiasRestaurarRechazaCSRFyOrigin(t *testing.T) {
	server, client, ts := servidorConDB(t)
	dir := server.copiesDir
	db := server.cfg.Store

	if _, err := crearCopiaDeSeguridad(db, dir); err != nil {
		t.Fatal(err)
	}

	page := body(t, get(t, client, ts.URL+"/copias"))
	var copia string
	for _, line := range strings.Split(page, "\n") {
		if idx := strings.Index(line, `value="datos-`); idx >= 0 {
			copia = line[idx+len(`value="`):]
			copia = copia[:strings.Index(copia, `"`)]
			break
		}
	}
	if copia == "" {
		t.Fatalf("no se listó ninguna copia:\n%s", page)
	}

	// Sin token CSRF: 403.
	resp := postForm(t, client, ts, "/copias/restaurar", ts.URL, map[string]string{"copia": copia})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("restaurar sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	// Con token pero Origin ajeno: 403.
	csrf := csrfOf(t, client, ts, "/copias")
	resp = postForm(t, client, ts, "/copias/restaurar", "http://otro.example", map[string]string{"csrf": csrf, "copia": copia})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("restaurar con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}
}

func TestImportarCreaCopiaDeSeguridad(t *testing.T) {
	server, client, ts := servidorConDB(t)
	dir := server.copiesDir

	antes := contarCopias(t, dir)

	csrf := csrfOf(t, client, ts, "/importar")
	content := sampleXLSX(t, "2026-12", "500 Bs por dólar y 5 pesos por bolívar", "COLECTA ESPECIAL", map[int]any{sample.Cell(0, 0): 1500})
	resp := multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf, "convencion": "nation"}, "archivo", "plantilla.xlsx", content)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("la importación debió redirigir: %d", resp.StatusCode)
	}

	despues := contarCopias(t, dir)
	if despues <= antes {
		t.Errorf("antes de importar se debió crear una copia de seguridad: antes %d, después %d", antes, despues)
	}
}

func TestSalirFlujo(t *testing.T) {
	server, client, ts := servidorConDB(t)
	server.shutdownDelay = time.Hour

	// GET /salir muestra la confirmación (exige sesión).
	page := body(t, get(t, client, ts.URL+"/salir"))
	for _, want := range []string{"Salir de SAFIPUV", `name="csrf"`, `action="/salir"`} {
		if !strings.Contains(page, want) {
			t.Errorf("la confirmación de salida debía contener %q:\n%s", want, page)
		}
	}

	antes := contarCopias(t, server.copiesDir)

	// POST /salir hace la copia de seguridad, muestra la página de salida y pide el apagado.
	csrf := csrfOf(t, client, ts, "/salir")
	resp := postForm(t, client, ts, "/salir", ts.URL, map[string]string{"csrf": csrf})
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("POST /salir debía responder 200 con la salida: %d", resp.StatusCode)
	}
	page = body(t, resp)
	if !strings.Contains(page, "SAFIPUV se ha cerrado") {
		t.Errorf("la página de salida debía confirmar el cierre:\n%s", page)
	}

	// La despedida no lleva la barra de navegación ni la identidad, y el apagado espera a que el navegador cargue sus estilos.
	for _, nope := range []string{"Mis datos", `aria-label="Principal"`} {
		if strings.Contains(page, nope) {
			t.Errorf("la página de salida no debía contener %q", nope)
		}
	}
	if !strings.Contains(page, "/static/css/style.css") {
		t.Error("la página de salida debía usar la hoja de estilos")
	}
	select {
	case <-server.shutdownCh:
		t.Error("el apagado debía esperar unos segundos para que se vea la despedida con formato")
	default:
	}

	// Se creó una copia al salir.
	despues := contarCopias(t, server.copiesDir)
	if despues <= antes {
		t.Errorf("al salir se debió guardar una copia de seguridad: antes %d, después %d", antes, despues)
	}
}

// seedMesNacion crea una base con un solo mes 2026-10 (Nación) para pruebas que no usan copias.
func seedMesNacion(t *testing.T) *store.Store {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "datos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	book := &legacy.Book{
		Year: 2026,
		Months: []legacy.MonthConfig{
			{Month: "2026-10", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}},
		},
		Entries: []legacy.Entry{
			{Month: "2026-10", Church: "A", Pastor: "UNO", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "ves", Amount: "1000"},
			{Month: "2026-10", Church: "A", Pastor: "UNO", Original: "CONVENCION REG.", Key: engine.Convencion, Currency: "ves", Amount: "100"},
		},
	}
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}
	return db
}
