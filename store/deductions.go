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

// DeductionAccount es la cuenta de egreso en que se asienta el pago de la deducción de un nivel.
func DeductionAccount(level engine.Level) (string, error) {
	switch level {
	case engine.LevelDistrict:
		return engine.AccountDistrict, nil
	case engine.LevelRegion:
		return engine.AccountRegion, nil
	case engine.LevelNation:
		return engine.AccountNation, nil
	default:
		return "", fmt.Errorf("el nivel %q no recibe deducciones: use distrito, región o nacional", level)
	}
}

// PaymentLine es un renglón de pago: cuánto de la deuda en su moneda de origen se aplica y cuánto se pagó, en la
// misma moneda o en otra. La conversión entre ambas la calcula quien arma el renglón con las tasas del mes.
type PaymentLine struct {
	AppliedCurrency string
	Applied         *big.Rat
	PaidCurrency    string
	Paid            *big.Rat
}

// DeductionPaymentRow es un renglón de pago ya guardado.
type DeductionPaymentRow struct {
	ID              int64
	Month           string
	Level           engine.Level
	AppliedCurrency string
	Applied         *big.Rat
	PaidCurrency    string
	Paid            *big.Rat
	PostingID       int64
	CreatedAt       string
}

var validCurrencies = map[string]bool{CurrencyVES: true, CurrencyUSD: true, CurrencyCOP: true}

// DeductionApplied dice cuánto de la deuda de un nivel ya se pagó, por moneda de origen.
func (s *Store) DeductionApplied(month string, level engine.Level) (map[string]*big.Rat, error) {
	applied := map[string]*big.Rat{CurrencyVES: new(big.Rat), CurrencyUSD: new(big.Rat), CurrencyCOP: new(big.Rat)}

	rows, err := s.db.Query("SELECT applied_currency, applied FROM deduction_payments WHERE month = ? AND level = ?", month, string(level))
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var currency, text string
		if err := rows.Scan(&currency, &text); err != nil {
			return nil, err
		}

		value, err := engine.ParseAmount(text)
		if err != nil {
			return nil, err
		}

		applied[currency].Add(applied[currency], value)
	}

	return applied, rows.Err()
}

// DeductionPayments lista los renglones de pago de un mes, en el orden en que se hicieron.
func (s *Store) DeductionPayments(month string) ([]DeductionPaymentRow, error) {
	rows, err := s.db.Query(`SELECT id, level, applied_currency, applied, paid_currency, paid, posting_id, created_at
		FROM deduction_payments WHERE month = ? ORDER BY id`, month)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var list []DeductionPaymentRow

	for rows.Next() {
		row := DeductionPaymentRow{Month: month}

		var level, applied, paid string
		if err := rows.Scan(&row.ID, &level, &row.AppliedCurrency, &applied, &row.PaidCurrency, &paid, &row.PostingID, &row.CreatedAt); err != nil {
			return nil, err
		}

		row.Level = engine.Level(level)

		if row.Applied, err = engine.ParseAmount(applied); err != nil {
			return nil, err
		}

		if row.Paid, err = engine.ParseAmount(paid); err != nil {
			return nil, err
		}

		list = append(list, row)
	}

	return list, rows.Err()
}

// RecordDeductionPayment guarda un pago de la deducción de un nivel con todos sus renglones y su asiento, todo o nada.
// owed es la deuda de ese nivel por moneda de origen: por moneda de origen, lo ya aplicado más lo de este pago nunca
// supera lo debido (se paga en partes, nunca de más ni compensando entre monedas). El asiento lleva solo las monedas
// pagadas. date (AAAA-MM-DD) y reference son opcionales.
func (s *Store) RecordDeductionPayment(month string, level engine.Level, date, reference string, lines []PaymentLine, owed map[string]*big.Rat) (int64, error) {
	if err := s.guardOpen(month); err != nil {
		return 0, err
	}

	code, err := DeductionAccount(level)
	if err != nil {
		return 0, err
	}

	if len(lines) == 0 {
		return 0, errors.New("el pago no tiene renglones")
	}

	paid := accounting.Zero()
	newlyApplied := map[string]*big.Rat{CurrencyVES: new(big.Rat), CurrencyUSD: new(big.Rat), CurrencyCOP: new(big.Rat)}

	for _, line := range lines {
		if !validCurrencies[line.AppliedCurrency] || !validCurrencies[line.PaidCurrency] {
			return 0, errors.New("la moneda debe ser ves, usd o cop")
		}

		if line.Applied == nil || line.Paid == nil || line.Applied.Sign() <= 0 || line.Paid.Sign() <= 0 {
			return 0, errors.New("lo aplicado y lo pagado deben ser mayores que cero")
		}

		paid = paid.Plus(inCurrency(line.PaidCurrency, line.Paid))
		newlyApplied[line.AppliedCurrency].Add(newlyApplied[line.AppliedCurrency], line.Applied)
	}

	// El asiento pasa por las mismas reglas de todo asiento (mes válido, no del libro, fecha del mes, centavos).
	posting := Posting{
		Month: month, Date: date, Code: code, Reference: reference, Amount: paid,
		Concept: "PAGO DE " + strings.ToUpper(levelNoun(level)),
	}

	clean, err := s.checkPosting(posting)
	if err != nil {
		return 0, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}

	defer func() { _ = tx.Rollback() }()

	previous := map[string]*big.Rat{CurrencyVES: new(big.Rat), CurrencyUSD: new(big.Rat), CurrencyCOP: new(big.Rat)}

	rows, err := tx.Query("SELECT applied_currency, applied FROM deduction_payments WHERE month = ? AND level = ?", month, string(level))
	if err != nil {
		return 0, err
	}

	for rows.Next() {
		var currency, text string
		if err := rows.Scan(&currency, &text); err != nil {
			_ = rows.Close()

			return 0, err
		}

		value, err := engine.ParseAmount(text)
		if err != nil {
			_ = rows.Close()

			return 0, err
		}

		previous[currency].Add(previous[currency], value)
	}

	if err := rows.Err(); err != nil {
		_ = rows.Close()

		return 0, err
	}

	_ = rows.Close()

	for _, currency := range []string{CurrencyVES, CurrencyUSD, CurrencyCOP} {
		due := owed[currency]
		if due == nil {
			due = new(big.Rat)
		}

		pending := new(big.Rat).Sub(due, previous[currency])
		if newlyApplied[currency].Cmp(pending) > 0 {
			return 0, fmt.Errorf("el pago supera lo pendiente en %s: quedan %s", strings.ToUpper(currency), engine.Format2(pending))
		}
	}

	result, err := tx.Exec(insertPosting, clean.args()...)
	if err != nil {
		return 0, err
	}

	postingID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}

	now := time.Now().UTC().Format(time.RFC3339)

	for _, line := range lines {
		if _, err := tx.Exec(`INSERT INTO deduction_payments(month, level, applied_currency, applied, paid_currency, paid, posting_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			month, string(level), line.AppliedCurrency, decimal(line.Applied), line.PaidCurrency, decimal(line.Paid), postingID, now); err != nil {
			return 0, err
		}
	}

	return postingID, tx.Commit()
}

func levelNoun(level engine.Level) string {
	switch level {
	case engine.LevelDistrict:
		return "deducción distrital"
	case engine.LevelRegion:
		return "deducción regional"
	default:
		return "deducción nacional"
	}
}
