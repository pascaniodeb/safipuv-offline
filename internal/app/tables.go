// Las tablas de consulta (matriz por pastor, lista de la Única y estado de un fondo) listas
// para escribir a Excel. La terminal y la interfaz local usan las mismas: el botón de la
// pantalla y el comando no pueden producir tablas distintas.

package app

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/export"
	"github.com/pascaniodeb/safipuv-offline/store"
)

var monthAbbrevs = []string{"ENE", "FEB", "MAR", "ABR", "MAY", "JUN", "JUL", "AGO", "SEP", "OCT", "NOV", "DIC"}

// MonthAbbrev es la abreviatura de un mes AAAA-MM: 2026-03 es MAR.
func MonthAbbrev(month string) string {
	_, number, ok := strings.Cut(month, "-")
	if !ok {
		return month
	}

	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || n > 12 {
		return month
	}

	return monthAbbrevs[n-1]
}

// ParseCurrency valida la moneda de una consulta: ves, usd o cop; vacío es bolívares.
func ParseCurrency(text string) (string, error) {
	currency := strings.ToLower(strings.TrimSpace(text))
	if currency == "" {
		currency = store.CurrencyVES
	}

	if currency != store.CurrencyVES && currency != store.CurrencyUSD && currency != store.CurrencyCOP {
		return "", fmt.Errorf("la moneda debe ser ves, usd o cop: %q", currency)
	}

	return currency, nil
}

// CurrencyBalance toma de un saldo la moneda elegida.
func CurrencyBalance(balance accounting.Balance, currency string) *big.Rat {
	switch currency {
	case store.CurrencyUSD:
		return balance.USD
	case store.CurrencyCOP:
		return balance.COP
	default:
		return balance.VES
	}
}

// excelAmount es un monto para la hoja de Excel: número a dos decimales, o vacío si es cero.
func excelAmount(value *big.Rat) any {
	if value.Sign() == 0 {
		return nil
	}

	number, _ := engine.MustAmount(engine.Format2(value)).Float64()

	return number
}

// MatrixView es la matriz de una ofrenda en un año, lista para mostrar o escribir a Excel.
// Solo se muestran los meses con entregas, para que la tabla quepa.
type MatrixView struct {
	Matrix      *store.OfferingMatrix
	Currency    string
	Label       string // el nombre de la casilla, o los que tuvo si es temporal
	Title       string
	ShownMonths []int    // los índices, dentro de matrix.Months, de los meses con entregas
	Abbrevs     []string // la abreviatura de cada mes mostrado
	Table       export.Table
}

// MatrixView arma la vista de la matriz en la moneda elegida. El título y los montos son los
// mismos que imprime la terminal.
func BuildMatrixView(matrix *store.OfferingMatrix, currency string) (*MatrixView, error) {
	currency, err := ParseCurrency(currency)
	if err != nil {
		return nil, err
	}

	label := matrix.Key.Label()
	if len(matrix.Names) > 0 {
		label = strings.Join(matrix.Names, " / ")
	}

	view := &MatrixView{Matrix: matrix, Currency: currency, Label: label}

	for i, month := range matrix.Months {
		if _, ok := matrix.Totals[month]; ok {
			view.ShownMonths = append(view.ShownMonths, i)
			view.Abbrevs = append(view.Abbrevs, MonthAbbrev(month))
		}
	}

	view.Title = fmt.Sprintf("%s %d, en %s (tal como se recibió; sin convertir)", label, matrix.Year, strings.ToUpper(currency))
	view.Table = matrixTable(view)

	return view, nil
}

func matrixTable(view *MatrixView) export.Table {
	matrix := view.Matrix

	headers := []string{"IGLESIA", "PASTOR", "CÉDULA"}
	headers = append(headers, view.Abbrevs...)
	headers = append(headers, "TOTAL")

	rows := make([][]any, 0, len(matrix.Rows)+1)

	cell := func(balance accounting.Balance, ok bool) any {
		if !ok {
			return nil
		}

		return excelAmount(CurrencyBalance(balance, view.Currency))
	}

	for _, row := range matrix.Rows {
		line := []any{row.Church, row.Pastor, row.Cedula}

		for _, i := range view.ShownMonths {
			value := accounting.Zero()
			if balance, ok := row.ByMonth[matrix.Months[i]]; ok {
				value = balance
			}

			line = append(line, cell(value, true))
		}

		rows = append(rows, append(line, cell(row.Total, true)))
	}

	totals := []any{"", "TOTALES", ""}

	for _, i := range view.ShownMonths {
		value := accounting.Zero()
		if balance, ok := matrix.Totals[matrix.Months[i]]; ok {
			value = balance
		}

		totals = append(totals, cell(value, true))
	}

	rows = append(rows, append(totals, cell(matrix.Total, true)))

	return export.Table{Title: view.Title, Headers: headers, Rows: rows}
}

// UnicaView es la lista de entrega de la Única Sectorial de un año, lista para mostrar o
// escribir a Excel.
type UnicaView struct {
	Payout *store.Payout
	Title  string
	Table  export.Table
}

// UnicaView arma la vista de la lista de entrega con su título.
func BuildUnicaView(payout *store.Payout) UnicaView {
	view := UnicaView{
		Payout: payout,
		Title:  fmt.Sprintf("Única Sectorial recogida en %d: entrega del %s %%", payout.Year, PercentText(payout.Percent)),
	}
	view.Table = unicaTable(view)

	return view
}

func unicaTable(view UnicaView) export.Table {
	payout := view.Payout

	headers := []string{"IGLESIA", "PASTOR", "CÉDULA", "ENTREGÓ Bs", "ENTREGÓ USD", "ENTREGÓ COP", "SE ENTREGA Bs", "SE ENTREGA USD", "SE ENTREGA COP", "FIRMA"}
	rows := make([][]any, 0, len(payout.Rows)+1)

	for _, row := range payout.Rows {
		rows = append(rows, []any{
			row.Church, row.Pastor, row.Cedula,
			excelAmount(row.Total.VES), excelAmount(row.Total.USD), excelAmount(row.Total.COP),
			excelAmount(row.Share.VES), excelAmount(row.Share.USD), excelAmount(row.Share.COP),
			"",
		})
	}

	rows = append(rows, []any{
		"", "TOTAL", "",
		excelAmount(payout.Total.VES), excelAmount(payout.Total.USD), excelAmount(payout.Total.COP),
		excelAmount(payout.Share.VES), excelAmount(payout.Share.USD), excelAmount(payout.Share.COP),
		"",
	})

	return export.Table{Title: view.Title, Headers: headers, Rows: rows}
}

// FundTable arma la tabla Excel del estado mes a mes de un fondo, en las monedas en que se
// recibió y se pagó, sin convertirlas.
func FundTable(fund store.Fund, months []store.FundMonth) export.Table {
	title := fmt.Sprintf("Fondo %s hasta %s (en las monedas en que se recibió y se pagó; sin convertir)", fund.Label, months[len(months)-1].Month)

	headers := []string{"MES", "ENTRÓ Bs", "ENTRÓ USD", "ENTRÓ COP", "SALIÓ Bs", "SALIÓ USD", "SALIÓ COP", "QUEDA Bs", "QUEDA USD", "QUEDA COP"}

	rows := make([][]any, 0, len(months)+1)

	for _, item := range months {
		rows = append(rows, []any{
			item.Month,
			excelAmount(item.Received.VES), excelAmount(item.Received.USD), excelAmount(item.Received.COP),
			excelAmount(item.Sent.VES), excelAmount(item.Sent.USD), excelAmount(item.Sent.COP),
			excelAmount(item.Closing.VES), excelAmount(item.Closing.USD), excelAmount(item.Closing.COP),
		})
	}

	totalReceived, totalSent, last := accounting.Zero(), accounting.Zero(), months[len(months)-1]
	for _, item := range months {
		totalReceived = totalReceived.Plus(item.Received)
		totalSent = totalSent.Plus(item.Sent)
	}

	rows = append(rows, []any{
		"TOTALES",
		excelAmount(totalReceived.VES), excelAmount(totalReceived.USD), excelAmount(totalReceived.COP),
		excelAmount(totalSent.VES), excelAmount(totalSent.USD), excelAmount(totalSent.COP),
		excelAmount(last.Closing.VES), excelAmount(last.Closing.USD), excelAmount(last.Closing.COP),
	})

	return export.Table{Title: title, Headers: headers, Rows: rows}
}
