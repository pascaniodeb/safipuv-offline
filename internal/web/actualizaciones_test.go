package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/internal/update"
)

// fakeUpdater devuelve lo que el test le indique, sin tocar internet.
type fakeUpdater struct {
	release    update.Release
	latestErr  error
	exe        []byte
	fetchErr   error
	fetchCalls int
}

func (f *fakeUpdater) Latest(context.Context) (update.Release, error) { return f.release, f.latestErr }

func (f *fakeUpdater) Fetch(_ context.Context, current string, release update.Release) ([]byte, error) {
	f.fetchCalls++
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}

	if newer, err := update.Newer(current, release); err != nil || !newer {
		return nil, update.ErrNotNewer
	}

	return f.exe, nil
}

func updateServer(t *testing.T, version string, fake *fakeUpdater) (*Server, *httptest.Server, *http.Client, string, *int) {
	t.Helper()

	db := seedDB(t)
	seedIdentity(t, db)

	exe := filepath.Join(t.TempDir(), "safipuv.exe")
	if err := os.WriteFile(exe, []byte("version vieja"), 0o755); err != nil {
		t.Fatal(err)
	}

	relaunched := 0

	server, err := New(Config{
		Store: db, Code: testCode, Log: io.Discard, DataDir: t.TempDir(), Version: version,
		Updater: fake, ExePath: exe, Relaunch: func() error { relaunched++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	server.shutdownDelay = 0

	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)

	client := newClient(t)
	login(t, client, ts)

	return server, ts, client, exe, &relaunched
}

func newRelease(number string) update.Release {
	return update.Release{Tag: "safipuv-" + number, Number: map[string]int{"005": 5, "006": 6, "007": 7}[number], Notes: "Mejoras de prueba"}
}

func TestActualizacionesBuscaEInstalaUnaVersionNueva(t *testing.T) {
	fake := &fakeUpdater{release: newRelease("007"), exe: []byte("version nueva")}
	server, ts, client, exe, relaunched := updateServer(t, "safipuv-005", fake)

	page := body(t, get(t, client, ts.URL+"/actualizaciones"))
	for _, want := range []string{"Actualizaciones", "safipuv-005", "Buscar actualización", "/actualizaciones/buscar"} {
		if !strings.Contains(page, want) {
			t.Errorf("la pantalla debía contener %q", want)
		}
	}

	if strings.Contains(page, "/actualizaciones/instalar") {
		t.Error("antes de buscar no debe haber botón de instalar")
	}

	csrf := csrfOf(t, client, ts, "/actualizaciones")
	resp := postForm(t, client, ts, "/actualizaciones/buscar", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("buscar debía volver por PRG: %d", resp.StatusCode)
	}

	page = body(t, get(t, client, ts.URL+"/actualizaciones"))
	for _, want := range []string{"safipuv-007", "Mejoras de prueba", "Instalar safipuv-007 ahora", "/actualizaciones/instalar", "copia de seguridad"} {
		if !strings.Contains(page, want) {
			t.Errorf("tras buscar debía contener %q", want)
		}
	}

	csrf = csrfOf(t, client, ts, "/actualizaciones")
	resp = postForm(t, client, ts, "/actualizaciones/instalar", ts.URL, map[string]string{"csrf": csrf})
	text := body(t, resp)

	if resp.StatusCode != http.StatusOK || !strings.Contains(text, "safipuv-007") || strings.Contains(text, `aria-label="Principal"`) {
		t.Fatalf("instalar debía mostrar la pantalla de actualizando sin barra: %d", resp.StatusCode)
	}

	if got, _ := os.ReadFile(exe); string(got) != "version nueva" {
		t.Errorf("el ejecutable debía ser el nuevo: %q", got)
	}

	if old, _ := os.ReadFile(exe + ".old"); string(old) != "version vieja" {
		t.Errorf("el anterior debía quedar como .old: %q", old)
	}

	if *relaunched != 1 {
		t.Errorf("debía reabrirse el programa una vez: %d", *relaunched)
	}

	select {
	case <-server.shutdownCh:
	default:
		t.Error("tras instalar el programa debía pedir su apagado")
	}

	if n := contarCopias(t, server.copiesDir); n < 1 {
		t.Error("antes de instalar debía guardarse una copia de seguridad")
	}
}

func TestActualizacionesYaTieneLaMasReciente(t *testing.T) {
	fake := &fakeUpdater{release: newRelease("005")}
	_, ts, client, _, _ := updateServer(t, "safipuv-005", fake)

	csrf := csrfOf(t, client, ts, "/actualizaciones")
	resp := postForm(t, client, ts, "/actualizaciones/buscar", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	page := body(t, get(t, client, ts.URL+"/actualizaciones"))
	if !strings.Contains(page, "Ya tiene la versión más reciente") || strings.Contains(page, "/actualizaciones/instalar") {
		t.Errorf("debía decir que ya está al día y no ofrecer instalar:\n%s", page)
	}
}

func TestActualizacionesFallosSeExplicanSinFiltrarDetalle(t *testing.T) {
	for _, c := range []struct {
		name string
		fake *fakeUpdater
		want string
	}{
		{"sin conexión", &fakeUpdater{latestErr: update.ErrOffline}, "No se pudo conectar con GitHub"},
		{"sin versiones", &fakeUpdater{latestErr: update.ErrNoRelease}, "Todavía no hay ninguna versión publicada"},
	} {
		_, ts, client, _, _ := updateServer(t, "safipuv-005", c.fake)
		csrf := csrfOf(t, client, ts, "/actualizaciones")
		resp := postForm(t, client, ts, "/actualizaciones/buscar", ts.URL, map[string]string{"csrf": csrf})
		_ = resp.Body.Close()

		page := body(t, get(t, client, ts.URL+"/actualizaciones"))
		if !strings.Contains(page, c.want) {
			t.Errorf("%s: debía decir %q", c.name, c.want)
		}
	}
}

func TestActualizacionesUnaVersionSinFirmaValidaNoSeInstala(t *testing.T) {
	fake := &fakeUpdater{release: newRelease("007"), fetchErr: update.ErrBadSignature}
	_, ts, client, exe, relaunched := updateServer(t, "safipuv-005", fake)

	csrf := csrfOf(t, client, ts, "/actualizaciones")
	resp := postForm(t, client, ts, "/actualizaciones/buscar", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	csrf = csrfOf(t, client, ts, "/actualizaciones")
	resp = postForm(t, client, ts, "/actualizaciones/instalar", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("un fallo debía volver a la pantalla: %d", resp.StatusCode)
	}

	page := body(t, get(t, client, ts.URL+"/actualizaciones"))
	if !strings.Contains(page, "no pasó la verificación de seguridad") || strings.Contains(page, "ed25519") {
		t.Errorf("debía explicar el rechazo sin detalle técnico:\n%s", page)
	}

	if got, _ := os.ReadFile(exe); string(got) != "version vieja" || *relaunched != 0 {
		t.Error("ante un rechazo no debía cambiar el ejecutable ni reabrirse")
	}
}

func TestActualizacionesInstalarExigeBuscarPrimeroYProtegeElPost(t *testing.T) {
	fake := &fakeUpdater{release: newRelease("007"), exe: []byte("nueva")}
	_, ts, client, exe, _ := updateServer(t, "safipuv-005", fake)

	csrf := csrfOf(t, client, ts, "/actualizaciones")

	// Sin buscar antes: no instala.
	resp := postForm(t, client, ts, "/actualizaciones/instalar", ts.URL, map[string]string{"csrf": csrf})
	_ = resp.Body.Close()

	if fake.fetchCalls != 0 {
		t.Error("sin buscar antes no debía descargarse nada")
	}

	// Origen ajeno y CSRF malo: rechazo.
	for name, check := range map[string]func() *http.Response{
		"origen ajeno": func() *http.Response {
			return postForm(t, client, ts, "/actualizaciones/buscar", "http://otro.example", map[string]string{"csrf": csrf})
		},
		"csrf malo": func() *http.Response {
			return postForm(t, client, ts, "/actualizaciones/buscar", ts.URL, map[string]string{"csrf": "00"})
		},
	} {
		r := check()
		_ = r.Body.Close()

		if r.StatusCode != http.StatusForbidden {
			t.Errorf("%s debía rechazarse: %d", name, r.StatusCode)
		}
	}

	if got, _ := os.ReadFile(exe); string(got) != "version vieja" {
		t.Error("el ejecutable no debía cambiar")
	}

	// Sin sesión, la pantalla pide entrar.
	anon := get(t, newClient(t), ts.URL+"/actualizaciones")
	_ = anon.Body.Close()

	if anon.StatusCode != http.StatusSeeOther || anon.Header.Get("Location") != "/acceso" {
		t.Errorf("sin sesión debía llevar a /acceso: %d %s", anon.StatusCode, anon.Header.Get("Location"))
	}
}

func TestActualizacionesUnaVersionDeDesarrolloNoSeActualiza(t *testing.T) {
	fake := &fakeUpdater{release: newRelease("007"), exe: []byte("nueva")}
	_, ts, client, _, _ := updateServer(t, "dev", fake)

	page := body(t, get(t, client, ts.URL+"/actualizaciones"))
	if !strings.Contains(page, "versión de desarrollo") || strings.Contains(page, "Buscar actualización") {
		t.Errorf("una versión de desarrollo no debe ofrecer buscar:\n%s", page)
	}
}
