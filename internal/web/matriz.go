package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
)

// matrizCell es lo que se muestra en una casilla de la matriz: el monto en la moneda
// elegida, o el guion si no hubo entrega.
type matrizCell struct {
	Text  string
	Empty bool
}

func matrizCellOf(balance accounting.Balance, currency string) matrizCell {
	value := app.CurrencyBalance(balance, currency)
	if value.Sign() == 0 {
		return matrizCell{Text: "—", Empty: true}
	}

	return matrizCell{Text: engine.FormatVE(value)}
}

type matrizRow struct {
	Church string
	Pastor string
	Cedula string
	Cells  []matrizCell
	Total  matrizCell
}

type matrizData struct {
	Base        baseData
	Mes         string
	Label       string
	Section     string
	Year        string
	Offering    string
	Offrendas   []offeringOption
	Currency    string
	CurrencyTag string
	Months      []string
	Rows        []matrizRow
	Totals      []matrizCell
	Total       matrizCell
	Notice      string
	Empty       string
}

type offeringOption struct {
	Key      string
	Label    string
	Selected bool
}

// handleMatriz muestra la matriz de una ofrenda en el año del mes: una fila por pastor con lo
// que entregó y cómo se suma. La ofrenda y la moneda se eligen por la query; el cálculo es el
// mismo de la terminal.
func (s *Server) handleMatriz(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")

		return
	}

	if !s.monthExists(mes) {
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

	year := mes[:4]

	number, err := strconv.Atoi(year)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")

		return
	}

	matrix, err := s.cfg.Store.OfferingMatrix(key, number)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	view, err := app.BuildMatrixView(matrix, currency)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data := matrizData{
		Base: s.base(r, "Matriz de "+app.MonthLabel(mes), ""), Mes: mes, Label: app.MonthLabel(mes), Section: "matriz",
		Year: year, Offering: string(key), Currency: currency, CurrencyTag: currencyTag(currency),
	}

	for _, candidate := range engine.Order {
		data.Offrendas = append(data.Offrendas, offeringOption{
			Key: string(candidate), Label: candidate.Label(), Selected: candidate == key,
		})
	}

	for _, abbrev := range view.Abbrevs {
		data.Months = append(data.Months, strings.ToLower(abbrev))
	}

	for _, row := range matrix.Rows {
		item := matrizRow{Church: row.Church, Pastor: row.Pastor, Cedula: row.Cedula}

		for _, i := range view.ShownMonths {
			balance, ok := row.ByMonth[matrix.Months[i]]
			if !ok {
				balance = accounting.Zero()
			}

			item.Cells = append(item.Cells, matrizCellOf(balance, currency))
		}

		item.Total = matrizCellOf(row.Total, currency)
		data.Rows = append(data.Rows, item)
	}

	for _, i := range view.ShownMonths {
		balance, ok := matrix.Totals[matrix.Months[i]]
		if !ok {
			balance = accounting.Zero()
		}

		data.Totals = append(data.Totals, matrizCellOf(balance, currency))
	}

	data.Total = matrizCellOf(matrix.Total, currency)

	if len(matrix.Names) > 1 {
		data.Notice = "La casilla guardó colectas distintas este año (" + strings.Join(matrix.Names, ", ") + "): los montos están sumados."
	}

	if len(matrix.Rows) == 0 {
		data.Empty = "Aún no hay entregas de " + view.Label + " en " + year + "."
	}

	s.render(w, r, "matriz", data)
}

// monthExists dice si el mes está guardado.
func (s *Server) monthExists(month string) bool {
	_, ok, err := s.monthOverview(month)

	return err == nil && ok
}
