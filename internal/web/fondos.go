package web

import (
	"errors"
	"math/big"
	"net/http"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// fundResumen resume el estado de un fondo desde su apertura hasta el último mes guardado.
type fundResumen struct {
	Fund       store.Fund
	HasOpening bool
	Opening    accounting.Balance
	Received   accounting.Balance
	Sent       accounting.Balance
	Closing    accounting.Balance
	Months     []store.FundMonth
	Movements  []store.FundMovement // todas las salidas del fondo, mes por mes
	Currencies []fundCurrencyTable  // una tabla por moneda que el fondo tocó
	Negative   []string             // los meses con saldo negativo, para avisar
	Error      string
}

// fundCurrencyTable es el estado del fondo en una sola moneda: nunca se mezclan.
type fundCurrencyTable struct {
	Code          string // VES, USD o COP
	Label         string // Bolívares (VES), …
	Used          bool   // false si el fondo no movió esa moneda en ningún mes
	Months        []fundCurrencyMonth
	TotalReceived string
	TotalSent     string
	FinalClosing  string
}

type fundCurrencyMonth struct {
	Month                            string
	Opening, Received, Sent, Closing string
}

// resumen arma el estado del fondo hasta el último mes guardado; sin apertura solo informa
// que falta fijarla, y sin meses nada se puede calcular.
func (s *Server) fundResumen(fund store.Fund, latest string) fundResumen {
	resumen := fundResumen{Fund: fund, Received: accounting.Zero(), Sent: accounting.Zero()}

	months, err := app.FundStatement(s.cfg.Store, fund.Name, latest)
	if err != nil {
		if errors.Is(err, store.ErrNoFundOpening) {
			return resumen
		}

		resumen.Error = err.Error()

		return resumen
	}

	resumen.HasOpening = true
	resumen.Months = months
	resumen.Opening = months[0].Opening
	resumen.Closing = months[len(months)-1].Closing

	for _, item := range months {
		resumen.Received = resumen.Received.Plus(item.Received)
		resumen.Sent = resumen.Sent.Plus(item.Sent)
		resumen.Movements = append(resumen.Movements, item.Movements...)

		if item.Closing.VES.Sign() < 0 || item.Closing.USD.Sign() < 0 || item.Closing.COP.Sign() < 0 {
			resumen.Negative = append(resumen.Negative, item.Month)
		}
	}

	resumen.Currencies = fundCurrencies(months)

	return resumen
}

// fundCurrencies arma el estado del fondo, una tabla por moneda, en el orden VES, USD, COP.
func fundCurrencies(months []store.FundMonth) []fundCurrencyTable {
	tables := []fundCurrencyTable{
		{Code: "VES", Label: "Bolívares (VES)"},
		{Code: "USD", Label: "Dólares (USD)"},
		{Code: "COP", Label: "Pesos (COP)"},
	}

	balanceOf := func(balance accounting.Balance, table fundCurrencyTable) string {
		switch table.Code {
		case "USD":
			return amountText(balance.USD)
		case "COP":
			return amountText(balance.COP)
		default:
			return amountText(balance.VES)
		}
	}

	for t := range tables {
		totalReceived, totalSent := new(big.Rat), new(big.Rat)

		for _, item := range months {
			month := fundCurrencyMonth{
				Month: item.Month, Opening: balanceOf(item.Opening, tables[t]), Received: balanceOf(item.Received, tables[t]),
				Sent: balanceOf(item.Sent, tables[t]), Closing: balanceOf(item.Closing, tables[t]),
			}

			switch tables[t].Code {
			case "USD":
				totalReceived.Add(totalReceived, item.Received.USD)
				totalSent.Add(totalSent, item.Sent.USD)
			case "COP":
				totalReceived.Add(totalReceived, item.Received.COP)
				totalSent.Add(totalSent, item.Sent.COP)
			default:
				totalReceived.Add(totalReceived, item.Received.VES)
				totalSent.Add(totalSent, item.Sent.VES)
			}

			tables[t].Months = append(tables[t].Months, month)

			if month.Opening != "—" || month.Received != "—" || month.Sent != "—" || month.Closing != "—" {
				tables[t].Used = true
			}
		}

		tables[t].TotalReceived = amountText(totalReceived)
		tables[t].TotalSent = amountText(totalSent)

		final := months[len(months)-1].Closing
		tables[t].FinalClosing = amountText(finalOf(final, tables[t].Code))
	}

	return tables
}

// amountText escribe un monto en formato venezolano; el cero queda en guion.
func amountText(value *big.Rat) string {
	if value == nil || value.Sign() == 0 {
		return "—"
	}

	return engine.FormatVE(value)
}

// handleFondos muestra los tres fondos con su saldo de apertura, sus entradas, sus salidas y
// su saldo actual, cada moneda por separado.
func (s *Server) handleFondos(w http.ResponseWriter, r *http.Request) {
	overviews, err := s.cfg.Store.MonthOverviews()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data := fondosData{Base: s.base(r, "Fondos", "fondos")}

	if len(overviews) > 0 {
		latest := overviews[0].Month

		for _, fund := range app.Funds() {
			data.Cards = append(data.Cards, s.fundResumen(fund, latest))
		}
	}

	s.render(w, r, "fondos", data)
}

// handleFondo abre un fondo: su estado mes a mes y el detalle de cada salida. Sin saldo de
// apertura muestra solo el formulario para fijarlo: suponer cero ocultaría lo que ya había en caja.
func (s *Server) handleFondo(w http.ResponseWriter, r *http.Request) {
	fund, err := app.FundNamed(r.PathValue("fondo"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Ese fondo no existe.")

		return
	}

	overviews, err := s.cfg.Store.MonthOverviews()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data := fondoData{
		Base: s.base(r, "Fondo "+fund.Label, "fondos"), Fund: fund,
		NoMonths: len(overviews) == 0,
	}

	if len(overviews) > 0 {
		data.Resumen = s.fundResumen(fund, overviews[0].Month)
	}

	s.render(w, r, "fondo", data)
}

// handleFondoApertura fija el saldo con que arranca el fondo y vuelve por PRG, con los errores
// junto a cada campo.
func (s *Server) handleFondoApertura(w http.ResponseWriter, r *http.Request) {
	fund, err := app.FundNamed(r.PathValue("fondo"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Ese fondo no existe.")

		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)

		return
	}

	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	mes := strings.TrimSpace(r.PostFormValue("mes"))
	balance, fieldErrors := parseWebBalance(map[string]string{
		"ves": r.PostFormValue("ves"), "usd": r.PostFormValue("usd"), "cop": r.PostFormValue("cop"),
	})

	if !monthShape.MatchString(mes) {
		fieldErrors["mes"] = "Escriba el mes de apertura, por ejemplo, enero de 2026."
	}

	if len(fieldErrors) > 0 {
		s.addFlash(r, "error", "Revise los campos indicados.")
		s.addFieldErrors(r, fieldErrors)
		http.Redirect(w, r, "/fondos/"+fund.Name, http.StatusSeeOther)

		return
	}

	if err := app.SetFundOpening(s.cfg.Store, fund.Name, mes, balance); err != nil {
		s.addFlash(r, "error", err.Error())

		if strings.Contains(err.Error(), "negativo") || strings.Contains(err.Error(), "decimales") {
			s.addFieldErrors(r, map[string]string{"ves": "Revise los montos: no pueden ser negativos ni tener más de dos decimales.",
				"usd": "Revise los montos: no pueden ser negativos ni tener más de dos decimales.",
				"cop": "Revise los montos: no pueden ser negativos ni tener más de dos decimales."})
		} else {
			s.addFieldErrors(r, map[string]string{"mes": "Revise el mes de apertura."})
		}

		http.Redirect(w, r, "/fondos/"+fund.Name, http.StatusSeeOther)

		return
	}

	s.addFlash(r, "ok", "Saldo de apertura de "+fund.Label+" guardado.")
	http.Redirect(w, r, "/fondos/"+fund.Name, http.StatusSeeOther)
}

// finalOf toma de un saldo la moneda elegida para los totales.
func finalOf(balance accounting.Balance, code string) *big.Rat {
	switch code {
	case "USD":
		return balance.USD
	case "COP":
		return balance.COP
	default:
		return balance.VES
	}
}
