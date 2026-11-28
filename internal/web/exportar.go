// Las descargas a Excel desde la interfaz: los mismos archivos que escribe la terminal, con el
// mismo cálculo de internal/app y la misma hoja oficial. Toda descarga es un GET de solo lectura
// que exige la sesión; el nombre del archivo sale de partes ya validadas (mes, ofrenda, fondo,
// año), nunca de texto libre del tesorero.

package web

import (
	// La hoja oficial va dentro del ejecutable; []byte solo necesita el import en blanco.
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/contabilidad"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/internal/export"
	"github.com/pascaniodeb/safipuv-offline/store"
)

//go:embed assets/contabilidad-sectorial.xlsx
var accountingTemplate []byte // excelMIME es el tipo de un libro de Excel moderno.
const excelMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// serveExcel escribe la tabla a un temporal y la manda como descarga con su nombre en español.
// El nombre nunca trae texto libre: lo arma el servidor con partes validadas.
// El temporal vive en dir (la carpeta de datos de SAFIPUV), nunca en /tmp, y siempre se borra.
func serveExcel(w http.ResponseWriter, dir string, table export.Table, filename string) error {
	tmp, err := os.CreateTemp(dir, "safipuv-descarga-*.xlsx")
	if err != nil {
		return err
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	if err := export.Write(tmp.Name(), table); err != nil {
		return err
	}

	data, err := os.ReadFile(tmp.Name())
	if err != nil {
		return err
	}

	w.Header().Set("Content-Type", excelMIME)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))

	_, err = w.Write(data)

	return err
}

// writeExcelTemplate responde una descarga escrita a partir de los bytes dados (la hoja oficial
// incluida en el ejecutable).
func writeExcelTemplate(w http.ResponseWriter, data []byte, filename string) {
	w.Header().Set("Content-Type", excelMIME)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))

	_, _ = w.Write(data)
}

// excelFromTemplate produce el libro final a partir de una plantilla en bytes.
func excelFromTemplate(dir string, template []byte, build func(path string) ([]byte, error)) ([]byte, error) {
	tmp, err := os.CreateTemp(dir, "safipuv-plantilla-*.xlsx")
	if err != nil {
		return nil, err
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(template); err != nil {
		_ = tmp.Close()

		return nil, err
	}

	if err := tmp.Close(); err != nil {
		return nil, err
	}

	return build(tmp.Name())
}

// handleContabilidadExcel descarga la hoja oficial del mes: la misma plantilla y el mismo
// resultado que el comando export-accounting.
func (s *Server) handleContabilidadExcel(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")

		return
	}

	result, err := s.cfg.Store.Statement(mes)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNoMonth):
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
		case errors.Is(err, store.ErrNoOpening):
			s.renderError(w, r, http.StatusNotFound, "El mes no tiene saldo de apertura: fíjelo primero.")
		case errors.Is(err, store.ErrBookMonth):
			s.renderError(w, r, http.StatusNotFound, "Ese mes viene del libro: no se reconstruye su contabilidad.")
		default:
			s.renderError(w, r, http.StatusInternalServerError, err.Error())
		}

		return
	}

	data, err := excelFromTemplate(s.cfg.DataDir, accountingTemplate, func(templatePath string) ([]byte, error) {
		out, err := os.CreateTemp(s.cfg.DataDir, "safipuv-hoja-*.xlsx")
		if err != nil {
			return nil, err
		}

		defer func() { _ = os.Remove(out.Name()) }()
		_ = out.Close()

		if err := contabilidad.Write(templatePath, out.Name(), result.Statement); err != nil {
			return nil, err
		}

		return os.ReadFile(out.Name())
	})
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	writeExcelTemplate(w, data, "contabilidad-sectorial-"+mes+".xlsx")
}

// handleMatrizExcel descarga la tabla de la matriz en la ofrenda y moneda pedidas.
func (s *Server) handleMatrizExcel(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) || !s.monthExists(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")

		return
	}

	key := engine.Key(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ofrenda"))))
	if key == "" {
		key = engine.Diezmos
	}

	if !key.Known() {
		s.renderError(w, r, http.StatusNotFound, "Esa ofrenda no existe.")

		return
	}

	currency, err := app.ParseCurrency(r.URL.Query().Get("moneda"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Esa moneda no existe.")

		return
	}

	matrix, err := s.cfg.Store.OfferingMatrix(key, mustYear(mes))
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	view, err := app.BuildMatrixView(matrix, currency)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	// El nombre sale de partes ya validadas: matriz-diezmos-2026-ves.xlsx.
	if err := serveExcel(w, s.cfg.DataDir, view.Table, "matriz-"+string(key)+"-"+mes[:4]+"-"+currency+".xlsx"); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
	}
}

// handleUnicaExcel descarga la lista de la Única del año pedido.
func (s *Server) handleUnicaExcel(w http.ResponseWriter, r *http.Request) {
	latest, ok, err := s.latestMonth()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Aún no hay meses: importe el primero.")

		return
	}

	year, _ := strconv.Atoi(latest[:4])

	if text := strings.TrimSpace(r.URL.Query().Get("anio")); text != "" {
		chosen, err := strconv.Atoi(text)
		if err != nil || chosen < 2000 || chosen > 2100 {
			s.renderError(w, r, http.StatusNotFound, "Ese año no existe.")

			return
		}

		year = chosen
	}

	payout, err := app.UnicaPayout(s.cfg.Store, year, nil)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	view := app.BuildUnicaView(payout)

	if err := serveExcel(w, s.cfg.DataDir, view.Table, fmt.Sprintf("unica-sectorial-%04d.xlsx", year)); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
	}
}

// handleFondoExcel descarga el estado mes a mes de un fondo.
func (s *Server) handleFondoExcel(w http.ResponseWriter, r *http.Request) {
	fund, err := app.FundNamed(r.PathValue("fondo"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Ese fondo no existe.")

		return
	}

	latest, ok, err := s.latestMonth()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Aún no hay meses: importe el primero.")

		return
	}

	months, err := app.FundStatement(s.cfg.Store, fund.Name, latest)
	if err != nil {
		if errors.Is(err, store.ErrNoFundOpening) {
			s.renderError(w, r, http.StatusNotFound, "El fondo no tiene saldo de apertura: fíjelo primero.")

			return
		}

		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	if err := serveExcel(w, s.cfg.DataDir, app.FundTable(fund, months), "fondo-"+fund.Name+"-"+latest+".xlsx"); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
	}
}

// latestMonth es el mes más reciente guardado.
func (s *Server) latestMonth() (string, bool, error) {
	overviews, err := s.cfg.Store.MonthOverviews()
	if err != nil || len(overviews) == 0 {
		return "", false, err
	}

	return overviews[0].Month, true, nil
}

// mustYear es el año de un mes AAAA-MM ya validado.
func mustYear(month string) int {
	year, _ := strconv.Atoi(month[:4])

	return year
}

// writeTable escribe una tabla compartida a un archivo, para las pruebas de identidad.
func writeTable(path string, table export.Table) error {
	return export.Write(path, table)
}
