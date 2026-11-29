package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/internal/sample"
)

func TestSubirLaPlantillaMuestraLaRevisionYNoGuardaNada(t *testing.T) {
	server, client, ts := servidorConDB(t)
	copias := contarCopias(t, server.copiesDir)
	csrf := csrfOf(t, client, ts, "/importar")
	content := sampleXLSX(t, "2026-12", "500 Bs por dólar y 5 pesos por bolívar", "COLECTA ESPECIAL", map[int]any{sample.Cell(0, 0): 1500, sample.Cell(7, 0): 200})

	resp := multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrf, "convencion": "nation", "nivel1": "sector"}, "archivo", "plantilla.xlsx", content)
	page := body(t, resp)

	for _, want := range []string{
		"Revise antes de guardar", "diciembre de 2026", "Todavía no se ha guardado nada", "1 pastores: 1 nuevos", "Lo recibido en cada moneda",
		"DIEZMOS", "1.500,00", "COLECTA ESPECIAL", "Sector", "Confirmar y guardar", `action="/importar/confirmar"`, `name="archivo64"`, `name="convencion" value="nation"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("la revisión debía contener %q", want)
		}
	}

	if after := get(t, client, ts.URL+"/meses/2026-12"); after.StatusCode != http.StatusNotFound {
		t.Errorf("revisar no debía crear el mes: %d", after.StatusCode)
	}

	if got := contarCopias(t, server.copiesDir); got != copias {
		t.Errorf("revisar no debía hacer copia de seguridad: antes %d, después %d", copias, got)
	}
}

func TestConfirmarLaRevisionExigeSesionYUnArchivoValido(t *testing.T) {
	_, client, ts := servidorConDB(t)
	csrf := csrfOf(t, client, ts, "/importar")

	// Sin CSRF: rechazo.
	resp := postEncoded(t, client, ts, "/importar/confirmar", ts.URL, map[string]string{"archivo64": "AAAA"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("confirmar sin CSRF debía ser 403: %d", resp.StatusCode)
	}

	// Origen ajeno: rechazo.
	resp = postEncoded(t, client, ts, "/importar/confirmar", "http://otro.example", map[string]string{"csrf": csrf, "archivo64": "AAAA"})
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("confirmar con Origin ajeno debía ser 403: %d", resp.StatusCode)
	}

	// Un archivo que no es base64, vacío o que no es una plantilla vuelve a Importar con su error, sin guardar.
	for name, value := range map[string]string{"no es base64": "%%%", "vacío": "", "no es una plantilla": "aG9sYQ=="} {
		resp = postEncoded(t, client, ts, "/importar/confirmar", ts.URL, map[string]string{"csrf": csrf, "archivo64": value, "mes": "2026-12"})
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/importar" {
			t.Errorf("%s debía volver a Importar: %d %s", name, resp.StatusCode, resp.Header.Get("Location"))
		}
	}

	if after := get(t, client, ts.URL+"/meses/2026-12"); after.StatusCode != http.StatusNotFound {
		t.Errorf("nada de eso debía crear el mes: %d", after.StatusCode)
	}
}

func TestLaRevisionAvisaSiElMesYaTienePastores(t *testing.T) {
	_, client, ts := servidorConDB(t)
	csrf := csrfOf(t, client, ts, "/importar")
	content := sampleXLSX(t, "2026-12", "500 Bs por dólar y 5 pesos por bolívar", "COLECTA ESPECIAL", map[int]any{sample.Cell(0, 0): 1500})

	resp := importConfirmed(t, client, ts, map[string]string{"csrf": csrf, "convencion": "nation"}, "archivo", "plantilla.xlsx", content)
	_ = resp.Body.Close()

	again := body(t, multipartPost(t, client, ts, "/importar", map[string]string{"csrf": csrfOf(t, client, ts, "/importar"), "convencion": "nation"}, "archivo", "plantilla.xlsx", content))
	if !strings.Contains(again, "ya tiene 1 pastores guardados") || !strings.Contains(again, "0 nuevos, 0 con montos distintos y 1 sin cambios") {
		t.Errorf("la revisión debía avisar que el mes ya está guardado:\n%s", again)
	}
}
