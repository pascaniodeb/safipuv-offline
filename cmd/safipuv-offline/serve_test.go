package main

import (
	"bytes"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/platform"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/internal/web"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// veFormat convierte un monto de la terminal (3000.00) al formato de la página (3.000,00).
func veFormat(dot string) string {
	negative := strings.HasPrefix(dot, "-")
	dot = strings.TrimPrefix(dot, "-")

	integer, fraction := dot[:len(dot)-3], dot[len(dot)-2:]

	var groups []string
	for len(integer) > 3 {
		groups = append([]string{integer[len(integer)-3:]}, groups...)
		integer = integer[:len(integer)-3]
	}

	groups = append([]string{integer}, groups...)

	result := strings.Join(groups, ".") + "," + fraction
	if negative {
		return "-" + result
	}

	return result
}

// TestWebReportMatchesCLIReport es la prueba de conformidad: cada número que imprime el comando
// report debe estar en la página del mes, con el mismo valor (formateado a la venezolana).
func TestWebReportMatchesCLIReport(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "datos.sqlite")

	db, err := store.Open(dbPath)
	if err != nil {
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

	if err := db.ImportPlantilla(sheet, store.MonthSettings{
		Month: "2026-11", USD: "500", COP: "5", ConventionLevel: engine.LevelRegion,
		TemporaryLevels: map[engine.Key]engine.Level{engine.Temporal1: engine.LevelSector},
	}); err != nil {
		t.Fatal(err)
	}

	emergency := engine.Emergency{
		From: "2026-01", To: "2026-12", Percent: big.NewRat(50, 1),
		Levels: []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion},
	}

	if _, err := db.DeclareEmergency(emergency, "Emergencia de prueba para la conformidad"); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// La terminal: el comando report sobre la misma base.
	var cli bytes.Buffer
	if err := run([]string{"report", "-db", dbPath, "-month", "2026-11"}, &cli); err != nil {
		t.Fatal(err)
	}

	// La web: el mismo mes por el servidor local.
	db2, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db2.Close() }()

	seedTestIdentity(t, db2)
	server, err := web.New(web.Config{Store: db2, Code: "123456", Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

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

	resp, err := client.Get(ts.URL + "/?codigo=123456")
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	resp, err = client.Get(ts.URL + "/meses/2026-11")
	if err != nil {
		t.Fatal(err)
	}

	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("la página del mes respondió %d: %s", resp.StatusCode, page)
	}

	html := string(page)

	// Cada monto impreso por la terminal debe estar en la página, con el mismo valor.
	amounts := regexp.MustCompile(`-?\d+\.\d{2}`).FindAllString(cli.String(), -1)
	if len(amounts) < 10 {
		t.Fatalf("el reporte de la terminal quedó corto: %q", cli.String())
	}

	for _, amount := range amounts {
		if want := veFormat(amount); !strings.Contains(html, want) {
			t.Errorf("el número %s de la terminal (%s en la página) no está en la página", amount, want)
		}
	}

	// Y las etiquetas del reparto y la emergencia también.
	for _, label := range []string{"DIEZMOS", "CONVENCIÓN", "ÚNICA SECTORIAL", "EVANGELISMO SECTORIAL", "Sector", "Distrito", "Región", "Nacional", "Deducción especial", "Total que suma el nivel nacional"} {
		if !strings.Contains(html, label) {
			t.Errorf("la página debía contener %q", label)
		}
	}
}

// TestServeUsaDataDirCuandoNoHayDb verifica que, sin -db, serve opera sobre la carpeta de
// datos de SAFIPUV (DataDir): el bloqueo de instancia única y el registro rotado se crean
// allí, nunca junto al .exe ni en el repositorio.
func TestServeUsaDataDirCuandoNoHayDb(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "datos.sqlite")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dataDir, err := platform.DataDir()
	if err != nil {
		t.Fatal(err)
	}

	go func() { _ = serve(io.Discard, db, dataDir, 0, true) }()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, e1 := os.Stat(filepath.Join(dataDir, "safipuv.lock")); e1 == nil {
			if _, e2 := os.Stat(filepath.Join(dataDir, "registro.log")); e2 == nil {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("serve no creó el bloqueo ni el registro en DataDir")
}

// TestCanjeDeCodigoRedirigeSinCodigo verifica que el código de acceso que viaja una sola vez
// en la URL se canjea por la cookie de sesión y el navegador termina en / sin el código:
// el tesorero nunca copia ni pega nada.
func TestCanjeDeCodigoRedirigeSinCodigo(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "datos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	seedTestIdentity(t, db)
	server, err := web.New(web.Config{Store: db, Code: "12345678", Log: io.Discard, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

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

	// Sin sesión: la raíz redirige a /acceso.
	resp, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/acceso" {
		t.Fatalf("sin sesión debía redirigir a /acceso: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Código correcto en la URL: cookie de sesión y 303 a /.
	resp, err = client.Get(ts.URL + "/?codigo=12345678")
	if err != nil {
		t.Fatal(err)
	}
	cookies := resp.Cookies()
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("código correcto debía redirigir a /: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var sesion *http.Cookie
	for _, c := range cookies {
		if c.Name == "safipuv_sesion" {
			sesion = c
		}
	}
	if sesion == nil || !sesion.HttpOnly || sesion.SameSite != http.SameSiteStrictMode {
		t.Fatalf("la cookie de sesión debe ser HttpOnly y SameSite=Strict: %+v", cookies)
	}

	// Tras el canje, la raíz se sirve sin el código en la URL.
	resp, err = client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("la raíz respondió %d tras el canje: %s", resp.StatusCode, page)
	}
	html := string(page)
	if strings.Contains(html, "codigo=") {
		t.Error("el código no debía permanecer en la URL tras el canje")
	}
	if !strings.Contains(html, "Inicio") {
		t.Error("tras entrar se debía ver el inicio")
	}
}

func seedTestIdentity(t *testing.T, db *store.Store) {
	t.Helper()

	if _, ok, _ := db.Identity(); ok {
		return
	}

	if err := db.SaveIdentity(store.Identity{SectorCode: "capital_centro_1", FirstNames: "Tesorero", LastNames: "De Prueba", Nationality: "V", Cedula: "12345678"}); err != nil {
		t.Fatal(err)
	}
}
