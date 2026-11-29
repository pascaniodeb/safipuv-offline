package web

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/contabilidad"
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

// handlePlantillaAsientos descarga la hoja oficial de contabilidad en blanco, con las fechas del mes si se pide uno
// (?mes=AAAA-MM): es la misma hoja que se exporta y la que se importa.
func (s *Server) handlePlantillaAsientos(w http.ResponseWriter, r *http.Request) {
	month := r.URL.Query().Get("mes")
	if month == "" || !monthShape.MatchString(month) {
		writeExcelTemplate(w, accountingTemplate, "contabilidad-sectorial.xlsx")

		return
	}

	first, err := time.Parse("2006-01", month)
	if err != nil {
		writeExcelTemplate(w, accountingTemplate, "contabilidad-sectorial.xlsx")

		return
	}

	data, err := excelFromTemplate(s.cfg.DataDir, accountingTemplate, func(templatePath string) ([]byte, error) {
		out, err := os.CreateTemp(s.cfg.DataDir, "safipuv-hoja-*.xlsx")
		if err != nil {
			return nil, err
		}

		defer func() { _ = os.Remove(out.Name()) }()
		_ = out.Close()

		if err := contabilidad.Write(templatePath, out.Name(), contabilidad.Statement{From: first, To: first.AddDate(0, 1, -1)}); err != nil {
			return nil, err
		}

		return os.ReadFile(out.Name())
	})
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	writeExcelTemplate(w, data, "contabilidad-sectorial-"+month+".xlsx")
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

		s.addFlash(r, "error", fmt.Sprintf("No se importó nada: hay %d cuentas con problemas. Corríjalas y vuelva a subir la hoja.", len(result.Problems)))
		s.addFieldErrors(r, map[string]string{"archivo": strings.Join(shown, "\n")})
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	message := fmt.Sprintf("Se registraron %d egresos.", result.Count)
	if result.Count == 1 {
		message = "Se registró 1 egreso."
	}

	if result.IgnoredIncome > 0 {
		message += fmt.Sprintf(" Los ingresos de la hoja (%d cuentas) no se registran: ya se calculan solos con los reportes.", result.IgnoredIncome)
	}

	s.addFlash(r, "ok", message)
	http.Redirect(w, r, back, http.StatusSeeOther)
}
