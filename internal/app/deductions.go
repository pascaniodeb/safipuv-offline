package app

import (
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// Destination es un destino de las deducciones del mes (distrito, región o nación) con su deuda por moneda de origen,
// lo que ya se pagó de ella y lo que queda. La deuda se lleva en las monedas en que se recibió; pagar en otra moneda
// es una conversión con las tasas del mes y no cambia la moneda de la deuda.
type Destination struct {
	Level    engine.Level
	Label    string
	Code     string
	Owed     accounting.Balance
	Applied  accounting.Balance
	Pending  accounting.Balance
	Special  bool // la deuda incluye lo que redirige la deducción especial
	Payments []store.DeductionPaymentRow
}

// DeductionsView es lo que el sector debe enviar en un mes y cómo va el pago.
type DeductionsView struct {
	Month        string
	Destinations []Destination
	RateUSD      *big.Rat
	RateCOP      *big.Rat
	rates        engine.Rates
}

func balanceOf(ves, usd, cop *big.Rat) accounting.Balance {
	return accounting.NewBalance(ves, usd, cop)
}

// redirected es lo que la deducción especial quita a un nivel (y suma a la nación), moneda por moneda y al centavo.
func redirected(emergency *engine.Emergency, month string, level engine.Level, shares map[engine.Level]LevelShare) accounting.Balance {
	zero := accounting.Zero()
	if emergency == nil || !emergency.Covers(month, level) {
		return zero
	}

	fraction := new(big.Rat).Quo(emergency.Percent, big.NewRat(100, 1))
	covered := accounting.Zero()

	for _, key := range engine.EmergencyKeys() {
		for _, line := range shares[level].Lines {
			if line.Key == key && line.Label != NucleusLabel {
				covered = covered.Plus(line.Amount)
			}
		}
	}

	return balanceOf(
		roundCents(new(big.Rat).Mul(covered.VES, fraction)),
		roundCents(new(big.Rat).Mul(covered.USD, fraction)),
		roundCents(new(big.Rat).Mul(covered.COP, fraction)),
	)
}

// Deductions calcula la deuda de cada destino por moneda de origen con el reparto del mes y la deducción especial
// vigente, y descuenta lo ya pagado.
func Deductions(db *store.Store, month string) (*DeductionsView, error) {
	report, err := db.Report(month)
	if err != nil {
		return nil, err
	}

	received, _, err := db.Received(month)
	if err != nil {
		return nil, err
	}

	list, err := Shares(received, report.Config.Rules)
	if err != nil {
		return nil, err
	}

	shares := map[engine.Level]LevelShare{}
	for _, share := range list {
		shares[share.Level] = share
	}

	emergency, err := db.ActiveEmergency(month)
	if err != nil {
		return nil, err
	}

	payments, err := db.DeductionPayments(month)
	if err != nil {
		return nil, err
	}

	cut := map[engine.Level]accounting.Balance{}
	for _, level := range []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion} {
		cut[level] = redirected(emergency, month, level, shares)
	}

	owed := map[engine.Level]accounting.Balance{
		engine.LevelDistrict: shares[engine.LevelDistrict].Total.Minus(cut[engine.LevelDistrict]),
		engine.LevelRegion:   shares[engine.LevelRegion].Total.Minus(cut[engine.LevelRegion]),
		engine.LevelNation:   shares[engine.LevelNation].Total.Plus(cut[engine.LevelSector]).Plus(cut[engine.LevelDistrict]).Plus(cut[engine.LevelRegion]),
	}

	view := &DeductionsView{Month: month, RateUSD: report.Config.Rates.USD, RateCOP: report.Config.Rates.COP, rates: report.Config.Rates}

	for _, level := range []engine.Level{engine.LevelDistrict, engine.LevelRegion, engine.LevelNation} {
		code, err := store.DeductionAccount(level)
		if err != nil {
			return nil, err
		}

		applied, err := db.DeductionApplied(month, level)
		if err != nil {
			return nil, err
		}

		destination := Destination{
			Level: level, Label: LevelLabel(string(level)), Code: code, Owed: owed[level],
			Applied: balanceOf(applied[store.CurrencyVES], applied[store.CurrencyUSD], applied[store.CurrencyCOP]),
		}

		// La deuda lleva la deducción especial si le quita a este nivel o, en la nación, si le suma lo que otros redirigen.
		switch level {
		case engine.LevelNation:
			destination.Special = hasAny(cut)
		default:
			destination.Special = hasAny(map[engine.Level]accounting.Balance{level: cut[level]})
		}

		destination.Pending = destination.Owed.Minus(destination.Applied)

		for _, payment := range payments {
			if payment.Level == level {
				destination.Payments = append(destination.Payments, payment)
			}
		}

		view.Destinations = append(view.Destinations, destination)
	}

	return view, nil
}

func hasAny(cut map[engine.Level]accounting.Balance) bool {
	for _, value := range cut {
		if value.VES.Sign() != 0 || value.USD.Sign() != 0 || value.COP.Sign() != 0 {
			return true
		}
	}

	return false
}

// Destination devuelve el destino de un nivel.
func (v *DeductionsView) Destination(level engine.Level) (Destination, bool) {
	for _, destination := range v.Destinations {
		if destination.Level == level {
			return destination, true
		}
	}

	return Destination{}, false
}

// PaymentRequest es lo que el tesorero pide en un renglón: cuánto de la deuda en una moneda de origen quiere saldar y
// en qué moneda lo paga. Lo que se paga lo calcula el programa con las tasas del mes.
type PaymentRequest struct {
	AppliedCurrency string
	Applied         *big.Rat
	PaidCurrency    string
}

// amountsIn arma un monto en una moneda para pasarlo por las tasas.
func amountsIn(currency string, value *big.Rat) engine.Amounts {
	switch currency {
	case store.CurrencyUSD:
		return engine.Amounts{USD: value}
	case store.CurrencyCOP:
		return engine.Amounts{COP: value}
	default:
		return engine.Amounts{VES: value}
	}
}

// Convert calcula lo que se paga por cada renglón: la misma cantidad si la moneda es la misma y, si no, la conversión
// con las tasas del mes redondeada al centavo. Verifica que cada moneda de origen no pase de lo pendiente.
func (v *DeductionsView) Convert(level engine.Level, requests []PaymentRequest) ([]store.PaymentLine, error) {
	destination, ok := v.Destination(level)
	if !ok {
		return nil, fmt.Errorf("el nivel %q no recibe deducciones", level)
	}

	if len(requests) == 0 {
		return nil, errors.New("indique al menos un renglón de pago")
	}

	pending := map[string]*big.Rat{store.CurrencyVES: destination.Pending.VES, store.CurrencyUSD: destination.Pending.USD, store.CurrencyCOP: destination.Pending.COP}
	asked := map[string]*big.Rat{store.CurrencyVES: new(big.Rat), store.CurrencyUSD: new(big.Rat), store.CurrencyCOP: new(big.Rat)}
	lines := make([]store.PaymentLine, 0, len(requests))

	for _, request := range requests {
		if pending[request.AppliedCurrency] == nil || pending[request.PaidCurrency] == nil {
			return nil, errors.New("la moneda debe ser bolívares, dólares o pesos")
		}

		if request.Applied == nil || request.Applied.Sign() <= 0 {
			return nil, errors.New("el monto a aplicar debe ser mayor que cero")
		}

		if roundCents(request.Applied).Cmp(request.Applied) != 0 {
			return nil, errors.New("el monto a aplicar admite como máximo dos decimales")
		}

		paid := new(big.Rat).Set(request.Applied)

		if request.AppliedCurrency != request.PaidCurrency {
			bolivares, err := v.rates.ToVES(amountsIn(request.AppliedCurrency, request.Applied))
			if err != nil {
				return nil, err
			}

			switch request.PaidCurrency {
			case store.CurrencyVES:
				paid = bolivares
			case store.CurrencyUSD:
				paid, err = v.rates.InUSD(bolivares)
			default:
				paid, err = v.rates.InCOP(bolivares)
			}

			if err != nil {
				return nil, err
			}

			paid = roundCents(paid)
		}

		if paid.Sign() <= 0 {
			return nil, errors.New("lo que se pagaría queda en cero al convertir: aplique un monto mayor")
		}

		asked[request.AppliedCurrency].Add(asked[request.AppliedCurrency], request.Applied)
		lines = append(lines, store.PaymentLine{AppliedCurrency: request.AppliedCurrency, Applied: request.Applied, PaidCurrency: request.PaidCurrency, Paid: paid})
	}

	for _, currency := range []string{store.CurrencyVES, store.CurrencyUSD, store.CurrencyCOP} {
		if asked[currency].Cmp(pending[currency]) > 0 {
			return nil, fmt.Errorf("el pago supera lo pendiente en %s: quedan %s", strings.ToUpper(currency), engine.Format2(pending[currency]))
		}
	}

	return lines, nil
}

// PayAllRequests arma los renglones para saldar todo lo pendiente de un destino. paidIn vacío paga cada moneda en su
// propia moneda de origen; ves, usd o cop convierten todo a esa moneda.
func PayAllRequests(destination Destination, paidIn string) []PaymentRequest {
	var requests []PaymentRequest

	for _, item := range []struct {
		currency string
		pending  *big.Rat
	}{{store.CurrencyVES, destination.Pending.VES}, {store.CurrencyUSD, destination.Pending.USD}, {store.CurrencyCOP, destination.Pending.COP}} {
		if item.pending.Sign() <= 0 {
			continue
		}

		target := paidIn
		if target == "" {
			target = item.currency
		}

		requests = append(requests, PaymentRequest{AppliedCurrency: item.currency, Applied: item.pending, PaidCurrency: target})
	}

	return requests
}

// PayDeduction registra un pago de la deducción de un nivel: calcula lo que se paga en cada renglón, lo asienta en las
// monedas pagadas y deja la deuda por pagar al día. Devuelve el número del asiento.
func PayDeduction(db *store.Store, month string, level engine.Level, date, reference string, requests []PaymentRequest) (int64, error) {
	view, err := Deductions(db, month)
	if err != nil {
		return 0, err
	}

	lines, err := view.Convert(level, requests)
	if err != nil {
		return 0, err
	}

	destination, _ := view.Destination(level)
	owed := map[string]*big.Rat{store.CurrencyVES: destination.Owed.VES, store.CurrencyUSD: destination.Owed.USD, store.CurrencyCOP: destination.Owed.COP}

	return db.RecordDeductionPayment(month, level, date, reference, lines, owed)
}
