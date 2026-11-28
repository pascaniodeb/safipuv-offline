package web

import (
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
)

type unicaRow struct {
	Church string
	Pastor string
	Cedula string
	Cells  []string // entregó en Bs, USD y COP, y se entrega en Bs, USD y COP
}

type unicaYear struct {
	Value    int
	Selected bool
}

type unicaData struct {
	Base      baseData
	Year      string
	Years     []unicaYear
	Percent   string
	Rows      []unicaRow
	Totals    []string // los mismos seis montos de las filas, para la fila del total
	Empty     string
	PrintedOn string
}

// handleUnica muestra la lista de entrega de la Única Sectorial del año: lo que entregó cada
// pastor y su parte, con la columna para firmar que reemplaza la hoja de control.
func (s *Server) handleUnica(w http.ResponseWriter, r *http.Request) {
	overviews, err := s.cfg.Store.MonthOverviews()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data := unicaData{Base: s.base(r, "Lista de la Única", "unica")}

	for _, overview := range overviews {
		year, _ := strconv.Atoi(overview.Month[:4])
		if len(data.Years) == 0 || data.Years[len(data.Years)-1].Value != year {
			data.Years = append(data.Years, unicaYear{Value: year})
		}
	}

	if len(data.Years) == 0 {
		data.Empty = "Aún no hay meses. Importe el primero para ver la lista de la Única."

		s.render(w, r, "unica", data)

		return
	}

	year := data.Years[0].Value

	if text := strings.TrimSpace(r.URL.Query().Get("anio")); text != "" {
		chosen, err := strconv.Atoi(text)
		if err != nil || chosen < 2000 || chosen > 2100 {
			s.renderError(w, r, http.StatusNotFound, "Ese año no existe.")

			return
		}

		year = chosen
	}

	for i := range data.Years {
		data.Years[i].Selected = data.Years[i].Value == year
	}

	payout, err := app.UnicaPayout(s.cfg.Store, year, nil)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data.Year = strconv.Itoa(year)
	data.Percent = app.PercentText(payout.Percent)
	data.PrintedOn = app.LongDateLabel(time.Now())

	for _, row := range payout.Rows {
		data.Rows = append(data.Rows, unicaRow{
			Church: row.Church, Pastor: row.Pastor, Cedula: row.Cedula,
			Cells: []string{
				celda(row.Total.VES).Text, celda(row.Total.USD).Text, celda(row.Total.COP).Text,
				celda(row.Share.VES).Text, celda(row.Share.USD).Text, celda(row.Share.COP).Text,
			},
		})
	}

	data.Totals = []string{
		celda(payout.Total.VES).Text, celda(payout.Total.USD).Text, celda(payout.Total.COP).Text,
		celda(payout.Share.VES).Text, celda(payout.Share.USD).Text, celda(payout.Share.COP).Text,
	}

	if len(payout.Rows) == 0 {
		data.Empty = "Aún no hay entregas de la Única en " + data.Year + "."
	}

	s.render(w, r, "unica", data)
}

// celda muestra un monto en formato venezolano; el cero queda en guion para no inventar cifras.
func celda(value *big.Rat) matrizCell {
	if value == nil || value.Sign() == 0 {
		return matrizCell{Text: "—", Empty: true}
	}

	return matrizCell{Text: engine.FormatVE(value)}
}
