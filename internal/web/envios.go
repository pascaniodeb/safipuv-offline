package web

import (
	"fmt"
	"math/big"
	"net/http"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// currencyTag escribe una moneda como se muestra en los avisos: «Pesos (COP)».
func currencyTag(currency string) string {
	switch strings.ToLower(currency) {
	case store.CurrencyVES:
		return "Bolívares (VES)"
	case store.CurrencyUSD:
		return "Dólares (USD)"
	case store.CurrencyCOP:
		return "Pesos (COP)"
	default:
		return strings.ToUpper(currency)
	}
}

// currencyCode escribe el código de una moneda (ves, usd o cop): VES, USD o COP.
func currencyCode(currency string) string {
	switch strings.ToLower(currency) {
	case store.CurrencyUSD:
		return "USD"
	case store.CurrencyCOP:
		return "COP"
	default:
		return "VES"
	}
}

var currencyNames = map[string]string{store.CurrencyVES: "Bolívares", store.CurrencyUSD: "Dólares", store.CurrencyCOP: "Pesos"}

// levelSlugs son los nombres de los destinos en las direcciones.
var levelSlugs = map[string]engine.Level{"distrito": engine.LevelDistrict, "region": engine.LevelRegion, "nacional": engine.LevelNation}

// levelSlug es el nombre de un destino en la dirección.
func levelSlug(level engine.Level) string {
	for slug, candidate := range levelSlugs {
		if candidate == level {
			return slug
		}
	}

	return string(level)
}

// maxPaymentRows es cuántos renglones de pago admite un pago repartido entre monedas.
const maxPaymentRows = 6

type enviosData struct {
	Base     baseData
	Mes      string
	Label    string
	Section  string
	FromBook bool
	Notice   string
	Error    string
	View     *app.DeductionsView
	Rows     []int
}

// handleEnvios muestra lo que el sector debe a cada destino por moneda de origen, lo ya pagado y cómo pagar el resto.
func (s *Server) handleEnvios(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")

		return
	}

	data := enviosData{Base: s.base(r, "Envíos de "+app.MonthLabel(mes), ""), Mes: mes, Label: app.MonthLabel(mes), Section: "envios"}

	for n := 1; n <= maxPaymentRows; n++ {
		data.Rows = append(data.Rows, n)
	}

	overviews, err := s.cfg.Store.MonthOverviews()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	found := false

	for _, overview := range overviews {
		if overview.Month == mes {
			found, data.FromBook = true, overview.FromBook
		}
	}

	if !found {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")

		return
	}

	if data.FromBook {
		data.Notice = app.BookMonthNotice
	} else if data.View, err = app.Deductions(s.cfg.Store, mes); err != nil {
		data.Error = err.Error()
	}

	s.render(w, r, "envios", data)
}

// inputVE escribe un monto como el formulario lo vuelve a leer: coma decimal y sin separador de miles (1234,56).
func inputVE(value *big.Rat) string { return strings.Replace(engine.Format2(value), ".", ",", 1) }

// paymentForm lee los renglones del formulario: «aplicar», «de» (moneda de la deuda) y «en» (moneda con que se paga;
// vacía es la misma de la deuda).
func paymentForm(r *http.Request, rows int) ([]app.PaymentRequest, error) {
	var requests []app.PaymentRequest

	for n := 1; n <= rows; n++ {
		text := strings.TrimSpace(r.PostFormValue(fmt.Sprintf("aplicar%d", n)))
		if text == "" {
			continue
		}

		applied, err := app.ParseVEAmount(text)
		if err != nil {
			return nil, fmt.Errorf("renglón %d: %w", n, err)
		}

		from := strings.ToLower(strings.TrimSpace(r.PostFormValue(fmt.Sprintf("de%d", n))))
		if from == "" {
			return nil, fmt.Errorf("renglón %d: elija la moneda de la deuda", n)
		}

		in := strings.ToLower(strings.TrimSpace(r.PostFormValue(fmt.Sprintf("en%d", n))))
		if in == "" {
			in = from
		}

		requests = append(requests, app.PaymentRequest{AppliedCurrency: from, Applied: applied, PaidCurrency: in})
	}

	return requests, nil
}

type reviewLine struct {
	AppliedCurrency string
	Applied         *big.Rat
	PaidCurrency    string
	Paid            *big.Rat
}

type confirmarEnviosData struct {
	Base        baseData
	Mes         string
	Label       string
	Section     string
	Destination app.Destination
	Slug        string
	Lines       []reviewLine
	TotalPaid   [3]*big.Rat // lo que lleva el asiento: bolívares, dólares y pesos
	After       [3]*big.Rat // lo que queda pendiente después, por moneda de origen
	Date        string
	Reference   string
	Hidden      []paymentHidden
}

type paymentHidden struct {
	N                 int
	Applied, From, In string
}

// handleEnviosRevisar calcula el pago (sin guardar nada) y lo muestra para confirmarlo.
func (s *Server) handleEnviosRevisar(w http.ResponseWriter, r *http.Request) {
	mes, level, ok := s.paymentTarget(w, r)
	if !ok {
		return
	}

	back := "/meses/" + mes + "/envios"

	view, err := app.Deductions(s.cfg.Store, mes)
	if err != nil {
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	destination, _ := view.Destination(level)

	var requests []app.PaymentRequest

	if r.PostFormValue("modo") == "todo" {
		in := strings.ToLower(strings.TrimSpace(r.PostFormValue("en")))
		if in == "origen" {
			in = ""
		}

		requests = app.PayAllRequests(destination, in)
	} else if requests, err = paymentForm(r, maxPaymentRows); err != nil {
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	lines, err := view.Convert(level, requests)
	if err != nil {
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, back, http.StatusSeeOther)

		return
	}

	data := confirmarEnviosData{
		Base: s.base(r, "Confirmar pago", ""), Mes: mes, Label: app.MonthLabel(mes), Section: "envios", Destination: destination, Slug: levelSlug(level),
		Date: strings.TrimSpace(r.PostFormValue("fecha")), Reference: strings.TrimSpace(r.PostFormValue("referencia")),
	}

	paid := map[string]*big.Rat{store.CurrencyVES: new(big.Rat), store.CurrencyUSD: new(big.Rat), store.CurrencyCOP: new(big.Rat)}
	after := map[string]*big.Rat{store.CurrencyVES: new(big.Rat).Set(destination.Pending.VES), store.CurrencyUSD: new(big.Rat).Set(destination.Pending.USD), store.CurrencyCOP: new(big.Rat).Set(destination.Pending.COP)}

	for i, line := range lines {
		data.Lines = append(data.Lines, reviewLine{AppliedCurrency: line.AppliedCurrency, Applied: line.Applied, PaidCurrency: line.PaidCurrency, Paid: line.Paid})
		data.Hidden = append(data.Hidden, paymentHidden{N: i + 1, Applied: inputVE(line.Applied), From: line.AppliedCurrency, In: line.PaidCurrency})

		paid[line.PaidCurrency].Add(paid[line.PaidCurrency], line.Paid)
		after[line.AppliedCurrency].Sub(after[line.AppliedCurrency], line.Applied)
	}

	data.TotalPaid = [3]*big.Rat{paid[store.CurrencyVES], paid[store.CurrencyUSD], paid[store.CurrencyCOP]}
	data.After = [3]*big.Rat{after[store.CurrencyVES], after[store.CurrencyUSD], after[store.CurrencyCOP]}

	s.render(w, r, "confirmar-envios", data)
}

// handleEnviosPagar registra el pago confirmado: lo vuelve a calcular y valida todo en el servidor y vuelve por PRG.
func (s *Server) handleEnviosPagar(w http.ResponseWriter, r *http.Request) {
	mes, level, ok := s.paymentTarget(w, r)
	if !ok {
		return
	}

	back := "/meses/" + mes + "/envios"

	requests, err := paymentForm(r, maxPaymentRows)
	if err == nil && r.PostFormValue("confirmar") != "si" {
		err = fmt.Errorf("revise el pago y confírmelo antes de asentarlo")
	}

	var id int64

	if err == nil {
		id, err = app.PayDeduction(s.cfg.Store, mes, level, strings.TrimSpace(r.PostFormValue("fecha")), strings.TrimSpace(r.PostFormValue("referencia")), requests)
	}

	if err != nil {
		s.addFlash(r, "error", err.Error())
	} else {
		s.addFlash(r, "ok", fmt.Sprintf("Pago registrado en el asiento %d.", id))
	}

	http.Redirect(w, r, back, http.StatusSeeOther)
}

// paymentTarget valida el mes, el destino, el formulario y el CSRF de un POST de pago.
func (s *Server) paymentTarget(w http.ResponseWriter, r *http.Request) (string, engine.Level, bool) {
	mes := r.PathValue("mes")

	level, known := levelSlugs[r.PathValue("nivel")]
	if !monthShape.MatchString(mes) || !known {
		s.renderError(w, r, http.StatusNotFound, "Ese pago no existe.")

		return "", "", false
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)

		return "", "", false
	}

	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return "", "", false
	}

	return mes, level, true
}
