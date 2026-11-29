package store

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
)

// Las monedas en que el tesorero puede enviar lo que se sugiere.
const (
	CurrencyVES = "ves"
	CurrencyUSD = "usd"
	CurrencyCOP = "cop"
)

// ErrAlreadyRemitted se devuelve al asentar los envíos de un mes que ya tiene asientos en las cuentas de deducción:
// asentarlos otra vez los duplicaría.
var ErrAlreadyRemitted = errors.New("el mes ya tiene asientos en las cuentas E-121, E-122 o E-123: quítelos con unpost antes de asentar de nuevo")

// Suggestion es un envío sugerido: lo que dice el reparto en bolívares exactos y lo mismo en la moneda con que el
// tesorero va a pagar, a centavos.
type Suggestion struct {
	engine.Remittance
	Currency string
	Paid     *big.Rat
}

// cents redondea a dos decimales, la mitad hacia afuera del cero.
func cents(value *big.Rat) *big.Rat { return engine.MustAmount(engine.Format2(value)) }

// Suggest dice qué enviar al distrito, la región y la nación con el reparto del mes y la emergencia vigente, en la
// moneda elegida (ves, usd o cop). No escribe nada. Convertir a dólares o pesos pide la tasa del mes.
func (s *Store) Suggest(month, currency string) ([]Suggestion, error) {
	currency = strings.ToLower(strings.TrimSpace(currency))
	if currency == "" {
		currency = CurrencyVES
	}

	if currency != CurrencyVES && currency != CurrencyUSD && currency != CurrencyCOP {
		return nil, fmt.Errorf("la moneda debe ser ves, usd o cop: %q", currency)
	}

	report, err := s.Report(month)
	if err != nil {
		return nil, err
	}

	emergency, err := s.ActiveEmergency(month)
	if err != nil {
		return nil, err
	}

	remittances, err := report.Remittances(emergency, month)
	if err != nil {
		return nil, err
	}

	suggestions := make([]Suggestion, 0, len(remittances))

	for _, remittance := range remittances {
		paid := remittance.Amount

		switch currency {
		case CurrencyUSD:
			paid, err = report.Config.Rates.InUSD(remittance.Amount)
		case CurrencyCOP:
			paid, err = report.Config.Rates.InCOP(remittance.Amount)
		}

		if err != nil {
			return nil, err
		}

		// Un envío que a centavos queda en cero (una fracción de dólar) no se sugiere.
		if cents(paid).Sign() == 0 {
			continue
		}

		suggestions = append(suggestions, Suggestion{Remittance: remittance, Currency: currency, Paid: cents(paid)})
	}

	return suggestions, nil
}

// concept es la descripción con que se asienta un envío. La deducción nacional se nombra cuando comparte la cuenta
// E-123 con renglones de emergencia, para que el libro las distinga.
func concept(item Suggestion, all []Suggestion) string {
	if item.Note != "" {
		return item.Note
	}

	if item.Code == engine.AccountNation {
		for _, other := range all {
			if other.IsEmergency() {
				return "DEDUCCIÓN NACIONAL"
			}
		}
	}

	return ""
}

// PostSuggestions asienta los envíos sugeridos de un mes en la moneda elegida, todos o ninguno. Un mes que vino del
// libro no se asienta, y un mes que ya tiene asientos en E-121, E-122 o E-123 tampoco, para no duplicarlos.
func (s *Store) PostSuggestions(month, currency string) ([]int64, error) {
	if err := s.guardOpen(month); err != nil {
		return nil, err
	}

	suggestions, err := s.Suggest(month, currency)
	if err != nil {
		return nil, err
	}

	if book, err := s.fromBook(month); err != nil {
		return nil, err
	} else if book {
		return nil, fmt.Errorf("%w: %s", ErrBookMonth, month)
	}

	if len(suggestions) == 0 {
		return nil, fmt.Errorf("el mes %s no tiene nada que enviar", month)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}

	defer func() { _ = tx.Rollback() }()

	var existing int
	if err := tx.QueryRow("SELECT COUNT(*) FROM postings WHERE month = ? AND code IN (?, ?, ?)",
		month, engine.AccountDistrict, engine.AccountRegion, engine.AccountNation).Scan(&existing); err != nil {
		return nil, err
	}

	if existing > 0 {
		return nil, fmt.Errorf("%w: %s", ErrAlreadyRemitted, month)
	}

	ids := make([]int64, 0, len(suggestions))
	now := time.Now().UTC().Format(time.RFC3339)

	for _, item := range suggestions {
		amount := accounting.Zero()

		switch item.Currency {
		case CurrencyVES:
			amount.VES = item.Paid
		case CurrencyUSD:
			amount.USD = item.Paid
		case CurrencyCOP:
			amount.COP = item.Paid
		}

		result, err := tx.Exec("INSERT INTO postings(month, code, concept, ves, usd, cop, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			month, item.Code, concept(item, suggestions), decimal(amount.VES), decimal(amount.USD), decimal(amount.COP), now)
		if err != nil {
			return nil, err
		}

		id, err := result.LastInsertId()
		if err != nil {
			return nil, err
		}

		ids = append(ids, id)
	}

	return ids, tx.Commit()
}
