package web

import (
	"fmt"
	"math"
	"math/big"
	"net/http"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/internal/app"
)

// Las gráficas son SVG armado aquí, sin librerías ni scripts. Las coordenadas son solo dibujo (float64): los montos que
// se muestran salen siempre de los números exactos.
const (
	chartWidth  = 720.0
	chartHeight = 240.0
	chartLeft   = 56.0
	chartRight  = 8.0
	chartTop    = 12.0
	chartBottom = 28.0
)

type chartRect struct {
	X, Y, W, H float64
	Class      string
	Title      string
}

type chartText struct {
	X, Y   float64
	Anchor string
	Text   string
}

type chartLine struct {
	X1, Y1, X2, Y2 float64
	Class          string
}

type chart struct {
	Title  string
	Width  float64
	Height float64
	Rects  []chartRect
	Texts  []chartText
	Lines  []chartLine
}

func ratFloat(value *big.Rat) float64 {
	number, _ := value.Float64()

	return number
}

func round1(value float64) float64 { return math.Round(value*10) / 10 }

// compact escribe un monto corto para el eje: 1,5 M, 350 mil, 820.
func compact(value float64) string {
	sign := ""
	if value < 0 {
		sign, value = "−", -value
	}

	switch {
	case value >= 1e6:
		return sign + strings.Replace(fmt.Sprintf("%.1f", value/1e6), ".", ",", 1) + " M"
	case value >= 1e3:
		return sign + fmt.Sprintf("%.0f mil", value/1e3)
	default:
		return sign + fmt.Sprintf("%.0f", value)
	}
}

// niceStep elige un paso redondo (1, 2 o 5 por una potencia de diez) para repartir el rango en unas cuatro marcas.
func niceStep(span float64) float64 {
	if span <= 0 {
		return 1
	}

	magnitude := math.Pow(10, math.Floor(math.Log10(span/4)))
	normalized := span / 4 / magnitude

	switch {
	case normalized <= 1:
		return magnitude
	case normalized <= 2:
		return 2 * magnitude
	case normalized <= 5:
		return 5 * magnitude
	default:
		return 10 * magnitude
	}
}

// axis arma la escala vertical de un rango con marcas redondas y devuelve la función que lleva un valor a su altura
// en el dibujo.
func axis(low, high float64, c *chart) func(float64) float64 {
	step := niceStep(high - low)
	first := math.Floor(low/step) * step
	last := math.Ceil(high/step) * step

	if last <= first {
		last = first + step
	}

	plotTop, plotBottom := chartTop, chartHeight-chartBottom
	scale := func(value float64) float64 {
		return round1(plotBottom - (value-first)/(last-first)*(plotBottom-plotTop))
	}

	for value := first; value <= last+step/2; value += step {
		y := scale(value)
		c.Lines = append(c.Lines, chartLine{X1: chartLeft, Y1: y, X2: chartWidth - chartRight, Y2: y, Class: "grafica-rejilla"})
		c.Texts = append(c.Texts, chartText{X: chartLeft - 6, Y: y + 4, Anchor: "end", Text: compact(value)})
	}

	return scale
}

func monthTick(c *chart, i, count int, label string) {
	slot := (chartWidth - chartLeft - chartRight) / float64(count)
	c.Texts = append(c.Texts, chartText{X: round1(chartLeft + slot*(float64(i)+0.5)), Y: chartHeight - 8, Anchor: "middle", Text: label})
}

// incomeExpenseChart dibuja dos barras por mes: lo que entró y lo que salió.
func incomeExpenseChart(view *app.DashboardView) chart {
	c := chart{Title: "Ingresos y egresos por mes", Width: chartWidth, Height: chartHeight}

	high := 0.0
	for _, month := range view.Months {
		high = math.Max(high, math.Max(ratFloat(month.Income), ratFloat(month.Expense)))
	}

	scale := axis(0, high, &c)
	zero := scale(0)
	slot := (chartWidth - chartLeft - chartRight) / float64(len(view.Months))
	barWidth := math.Min(slot*0.36, 26)

	for i, month := range view.Months {
		center := chartLeft + slot*(float64(i)+0.5)
		for k, bar := range []struct {
			value *big.Rat
			class string
			name  string
		}{{month.Income, "barra-ingreso", "Ingresos"}, {month.Expense, "barra-egreso", "Egresos"}} {
			top := scale(ratFloat(bar.value))
			c.Rects = append(c.Rects, chartRect{
				X: round1(center - barWidth + float64(k)*barWidth), Y: top, W: round1(barWidth - 1), H: round1(math.Max(zero-top, 0)),
				Class: bar.class, Title: fmt.Sprintf("%s de %s: %s", bar.name, month.Label, bar.value.FloatString(2)),
			})
		}

		monthTick(&c, i, len(view.Months), app.MonthShort(month.Month))
	}

	return c
}

// closingChart dibuja el saldo con que cerró cada mes; en rojo si quedó por debajo de cero.
func closingChart(view *app.DashboardView) chart {
	c := chart{Title: "Saldo al cierre de cada mes", Width: chartWidth, Height: chartHeight}

	low, high := 0.0, 0.0
	for _, month := range view.Months {
		value := ratFloat(month.Closing)
		low, high = math.Min(low, value), math.Max(high, value)
	}

	scale := axis(low, high, &c)
	zero := scale(0)
	slot := (chartWidth - chartLeft - chartRight) / float64(len(view.Months))
	barWidth := math.Min(slot*0.6, 40)

	for i, month := range view.Months {
		value := ratFloat(month.Closing)
		top, height, class := scale(value), 0.0, "barra-saldo"

		if value >= 0 {
			height = zero - top
		} else {
			top, height, class = zero, scale(value)-zero, "barra-negativa"
		}

		c.Rects = append(c.Rects, chartRect{
			X: round1(chartLeft + slot*(float64(i)+0.5) - barWidth/2), Y: top, W: round1(barWidth), H: round1(math.Max(height, 0)),
			Class: class, Title: fmt.Sprintf("Saldo al cierre de %s: %s", month.Label, month.Closing.FloatString(2)),
		})

		monthTick(&c, i, len(view.Months), app.MonthShort(month.Month))
	}

	c.Lines = append(c.Lines, chartLine{X1: chartLeft, Y1: zero, X2: chartWidth - chartRight, Y2: zero, Class: "grafica-cero"})

	return c
}

type panelData struct {
	Base       baseData
	View       *app.DashboardView
	Currency   string
	Currencies []currencyTab
	Income     chart
	Closing    chart
}

type currencyTab struct {
	Code, Label string
	Active      bool
}

var currencyLabels = map[string]string{"ves": "Bolívares", "usd": "Dólares", "cop": "Pesos"}

// handlePanel muestra el panel de ingresos, egresos y saldo, con gráficas y los meses de mayor ingreso y egreso.
func (s *Server) handlePanel(w http.ResponseWriter, r *http.Request) {
	view, err := app.Dashboard(s.cfg.Store, r.URL.Query().Get("moneda"))
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data := panelData{Base: s.base(r, "Panel", "panel"), View: view, Currency: strings.ToUpper(view.Currency)}

	for _, code := range app.Currencies {
		data.Currencies = append(data.Currencies, currencyTab{Code: code, Label: currencyLabels[code], Active: code == view.Currency})
	}

	if len(view.Months) > 0 {
		data.Income, data.Closing = incomeExpenseChart(view), closingChart(view)
	}

	s.render(w, r, "panel", data)
}
