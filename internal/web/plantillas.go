package web

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// maxProblemsShown es cuántos problemas de una importación se muestran; el resto se resume.
const maxProblemsShown = 12

// handlePlantillaReportes descarga la plantilla de importación de reportes (el mismo formato que la de v4), con los
// pastores del último mes cargado ya escritos.
func (s *Server) handlePlantillaReportes(w http.ResponseWriter, r *http.Request) {
	data, month, err := app.ReportTemplate(s.cfg.Store, strings.TrimSpace(r.URL.Query().Get("mes")))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "El mes debe escribirse AAAA-MM. Por ejemplo, 2026-12.")

		return
	}

	name := "plantilla-reportes.xlsx"
	if month != "" {
		name = "plantilla-reportes-" + month + ".xlsx"
	}

	writeExcelTemplate(w, data, name)
}

// handlePlantillaAsientos descarga la plantilla para importar asientos de contabilidad.
func (s *Server) handlePlantillaAsientos(w http.ResponseWriter, r *http.Request) {
	data, err := app.AccountingTemplate()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	writeExcelTemplate(w, data, "plantilla-contabilidad.xlsx")
}

// handleAsientosImportar registra los asientos de la plantilla de contabilidad en el mes: todos o ninguno.
func (s *Server) handleAsientosImportar(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	back := "/meses/" + mes + "/asientos"

	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")

		return
	}

	// Un mes del libro del tesorero es historial: no admite asientos. Se dice de entrada, sin leer el archivo.
	if view, err := app.Accounting(s.cfg.Store, mes); err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")

			return
		}
	} else if view.FromBook {
		s.addFlash(r, "error", "Ese mes viene del libro del tesorero: su contabilidad no se reconstruye ni admite asientos.")
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	if err := r.ParseMultipartForm(8 << 20); err != nil {
		s.addFlash(r, "error", "No se pudo leer el archivo enviado.")
		s.addFieldErrors(r, map[string]string{"archivo": "Elija un archivo .xlsx de la plantilla de contabilidad."})
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	file, header, err := r.FormFile("archivo")
	if err != nil || !strings.HasSuffix(strings.ToLower(header.Filename), ".xlsx") {
		s.addFlash(r, "error", "Elija el archivo .xlsx de la plantilla de contabilidad.")
		s.addFieldErrors(r, map[string]string{"archivo": "Elija un archivo que termine en .xlsx. Por ejemplo, asientos-diciembre.xlsx."})
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	defer func() { _ = file.Close() }()

	tmp, err := os.CreateTemp(s.cfg.DataDir, "safipuv-asientos-*.xlsx")
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo crear el archivo temporal.")

		return
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	_, copyErr := io.Copy(tmp, file)
	closeErr := tmp.Close()

	if copyErr != nil || closeErr != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo copiar el archivo enviado.")

		return
	}

	// Copia de seguridad antes de escribir, como en toda importación.
	if s.copiesDir != "" {
		if _, err := crearCopiaDeSeguridad(s.cfg.Store, s.copiesDir); err != nil {
			s.renderError(w, r, http.StatusInternalServerError, "No se pudo hacer la copia de seguridad antes de importar.")

			return
		}
	}

	result, err := app.ImportPostings(s.cfg.Store, mes, tmp.Name())
	if err != nil {
		if errors.Is(err, store.ErrBookMonth) || errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no admite asientos.")

			return
		}

		s.addFlash(r, "error", err.Error())
		s.addFieldErrors(r, map[string]string{"archivo": err.Error()})
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	if len(result.Problems) > 0 {
		shown := result.Problems
		if len(shown) > maxProblemsShown {
			shown = append(append([]string{}, shown[:maxProblemsShown]...), fmt.Sprintf("… y %d problemas más.", len(result.Problems)-maxProblemsShown))
		}

		s.addFlash(r, "error", fmt.Sprintf("No se importó nada: hay %d filas con problemas. Corríjalas y vuelva a subir el archivo.", len(result.Problems)))
		s.addFieldErrors(r, map[string]string{"archivo": strings.Join(shown, "\n")})
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	s.addFlash(r, "ok", fmt.Sprintf("Se registraron %d asientos.", result.Count))
	http.Redirect(w, r, back, http.StatusSeeOther)
}
