package app

import (
	"errors"
	"math/big"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// OfferingRow es una fila de montos del reporte, en bolívares exactos. USD y COP quedan en nil
// cuando el mes no trae su tasa y no se puede convertir.
type OfferingRow struct {
	Label string
	VES   *big.Rat
	USD   *big.Rat
	COP   *big.Rat
}

// LevelRow es lo que le toca a un nivel del reparto, en bolívares.
type LevelRow struct {
	Label  string
	Amount *big.Rat
}

// EmergencyLine es lo que pasa en un nivel con la emergencia: lo que le corresponde, lo que se
// redirige a la nación y lo que queda.
type EmergencyLine struct {
	Label      string
	Owed       *big.Rat
	Redirected *big.Rat
	Delivered  *big.Rat
}

// EmergencyView es el efecto de la emergencia vigente en el mes.
type EmergencyView struct {
	Name     string // el nombre que le dio la Tesorería Nacional; vacío = «Deducción especial»
	Percent  *big.Rat
	From     string
	To       string
	Lines    []EmergencyLine
	ToNation *big.Rat
}

// ReportView es el reporte de un mes listo para mostrar: los mismos números que el comando
// report de la terminal, con los montos exactos (cada interfaz los formatea como la suya).
type ReportView struct {
	Month      string
	Pastors    int
	Convention engine.Level
	Offerings  []OfferingRow // solo las ofrendas con total distinto de cero, como en la terminal
	Total      OfferingRow
	Levels     []LevelRow
	Emergency  *EmergencyView

	// Received es lo que entregaron los pastores, ofrenda por ofrenda, en la moneda original y sin convertir; ReceivedTotal
	// suma cada moneda. RateUSD (bolívares por dólar) y RateCOP (pesos por bolívar) son las tasas con que se convierte lo demás.
	Received []store.ReceivedLine
	// Shares es el reparto por nivel, ofrenda por ofrenda y moneda por moneda (sin convertir), como la hoja del tesorero.
	Shares        []LevelShare
	HasConvention bool // el mes trae montos de convención: solo entonces se elige y se muestra su nivel
	ReceivedTotal accounting.Balance
	RateUSD       *big.Rat
	RateCOP       *big.Rat
}

// Report calcula el reporte de un mes guardado.
func Report(db *store.Store, month string) (*ReportView, error) {
	report, err := db.Report(month)
	if err != nil {
		return nil, err
	}

	rates := report.Config.Rates

	view := &ReportView{Month: month, Pastors: len(report.Rows), Convention: report.Config.Rules.ConventionLevel, RateUSD: rates.USD, RateCOP: rates.COP}

	view.Received, view.ReceivedTotal, err = db.Received(month)
	if err != nil {
		return nil, err
	}

	for _, line := range view.Received {
		if line.Key == engine.Convencion {
			view.HasConvention = true
		}
	}

	view.Shares, err = Shares(view.Received, report.Config.Rules)
	if err != nil {
		return nil, err
	}

	for _, key := range report.Keys {
		total := report.Totals[key]
		if total.Sign() == 0 {
			continue
		}

		label := key.Label()
		if temporary, ok := report.Config.Rules.Temporaries[key]; ok {
			label = temporary.Name
		}

		view.Offerings = append(view.Offerings, OfferingRow{
			Label: label, VES: total,
			USD: converted(rates.InUSD, total), COP: converted(rates.InCOP, total),
		})
	}

	view.Total = OfferingRow{
		Label: "TOTAL", VES: report.Grand,
		USD: converted(rates.InUSD, report.Grand), COP: converted(rates.InCOP, report.Grand),
	}

	for _, level := range engine.Levels() {
		view.Levels = append(view.Levels, LevelRow{Label: LevelLabel(string(level)), Amount: report.ByLevel[level]})
	}

	active, err := db.ActiveEmergency(month)
	if err != nil {
		return nil, err
	}

	if active != nil {
		result, err := report.Emergency(*active, month)
		if err != nil {
			return nil, err
		}

		block := &EmergencyView{
			Name: active.Name, Percent: active.Percent, From: active.From, To: active.To, ToNation: result.ToNation,
		}

		for _, line := range result.Lines {
			name := LevelLabel(string(line.Level))
			if line.Level == engine.LevelSector {
				name = "Sector (aporte propio)"
			}

			block.Lines = append(block.Lines, EmergencyLine{
				Label: name, Owed: line.Owed, Redirected: line.Redirected, Delivered: line.Delivered,
			})
		}

		view.Emergency = block
	}

	return view, nil
}

// converted expresa un monto en otra moneda; nil si falta la tasa del mes.
func converted(convert func(*big.Rat) (*big.Rat, error), value *big.Rat) *big.Rat {
	result, err := convert(value)
	if err != nil {
		return nil
	}

	return result
}

// SetConvention fija el nivel al que va la convención de un mes.
func SetConvention(db *store.Store, month, convention string) error {
	if month == "" || convention == "" {
		return errors.New("faltan el mes y la convención")
	}

	return db.SetConvention(month, engine.Level(convention))
}

// MoneyLine es un monto con su código de moneda, listo para mostrar.
type MoneyLine struct {
	Code   string
	Amount string
}

// MonthCard es la tarjeta de un mes en la pantalla de inicio.
type MonthCard struct {
	Month      string
	Label      string
	Entries    int // líneas de montos del mes (no pastores)
	Pastors    int
	HasRate    bool
	Convention string
	FromBook   bool
	Emergency  bool
	// HasConvention dice si el mes trae montos de convención; sin ellos no se muestra su nivel.
	HasConvention bool
	Totals        []MoneyLine
}

// MonthCards lista los meses del más reciente al más antiguo, listos para el inicio.
func MonthCards(db *store.Store) ([]MonthCard, error) {
	overviews, err := db.MonthOverviews()
	if err != nil {
		return nil, err
	}

	cards := make([]MonthCard, 0, len(overviews))

	for _, overview := range overviews {
		card := MonthCard{
			Month: overview.Month, Label: MonthLabel(overview.Month), Entries: overview.Entries, Pastors: overview.Pastors, HasConvention: overview.HasConvention,
			HasRate: overview.HasRate, Convention: LevelLabel(string(overview.Convention)),
			FromBook: overview.FromBook, Emergency: overview.Emergency,
		}

		for _, item := range []struct {
			code  string
			value *big.Rat
		}{{"VES", overview.VES}, {"USD", overview.USD}, {"COP", overview.COP}} {
			if item.value.Sign() != 0 {
				card.Totals = append(card.Totals, MoneyLine{Code: item.code, Amount: engine.FormatVE(item.value)})
			}
		}

		cards = append(cards, card)
	}

	return cards, nil
}

// Dash es el texto que se muestra cuando un mes no trae tasa y no se puede convertir.
const Dash = "---"

// Amount2 escribe un monto al estilo de la terminal; Dash si es nil (sin tasa).
func Amount2(value *big.Rat) string {
	if value == nil {
		return Dash
	}

	return engine.Format2(value)
}
