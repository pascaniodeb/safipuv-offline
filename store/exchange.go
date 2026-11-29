package store

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
)

// ExchangeDescriptionMax es el largo máximo de la descripción de un cambio de divisas, como en v4.
const ExchangeDescriptionMax = 300

// Exchange es un cambio de divisas: el tesorero entregó From en FromCurrency y recibió To en ToCurrency.
type Exchange struct {
	ID           int64
	Month        string
	Date         string // AAAA-MM-DD; vacío al registrar toma el último día del mes
	FromCurrency string // ves, usd o cop
	From         *big.Rat
	ToCurrency   string
	To           *big.Rat
	Description  string
}

// ErrNotEnoughFunds se devuelve al cambiar más de lo que hay en la moneda que se entrega, como en v4.
var ErrNotEnoughFunds = errors.New("no alcanza el saldo")

// balanceIn arma un saldo con un monto en una sola moneda.
func balanceIn(currency string, value *big.Rat) accounting.Balance {
	balance := accounting.Zero()

	switch currency {
	case "ves":
		balance.VES = value
	case "usd":
		balance.USD = value
	case "cop":
		balance.COP = value
	}

	return balance
}

// amountIn lee de un saldo la moneda dada.
func amountIn(balance accounting.Balance, currency string) *big.Rat {
	switch currency {
	case "ves":
		return balance.VES
	case "usd":
		return balance.USD
	default:
		return balance.COP
	}
}

func currencyName(currency string) string {
	switch currency {
	case "ves":
		return "bolívares"
	case "usd":
		return "dólares"
	default:
		return "pesos"
	}
}

func validCurrency(currency string) bool {
	return currency == "ves" || currency == "usd" || currency == "cop"
}

// checkExchange valida el cambio y devuelve la fecha y la descripción ya normalizadas.
func checkExchange(exchange Exchange) (date, description string, err error) {
	if !validCurrency(exchange.FromCurrency) || !validCurrency(exchange.ToCurrency) {
		return "", "", errors.New("la moneda debe ser bolívares, dólares o pesos")
	}

	if exchange.FromCurrency == exchange.ToCurrency {
		return "", "", errors.New("elija una moneda distinta de la que entregó")
	}

	for _, amount := range []struct {
		name  string
		value *big.Rat
	}{{"lo que entregó", exchange.From}, {"lo que recibió", exchange.To}} {
		if amount.value == nil || amount.value.Sign() <= 0 {
			return "", "", fmt.Errorf("escriba %s: debe ser mayor que cero", amount.name)
		}

		if cents(amount.value).Cmp(amount.value) != 0 {
			return "", "", fmt.Errorf("%s no lleva más de dos decimales", amount.name)
		}
	}

	date = exchange.Date
	if date == "" {
		first, parseErr := time.Parse("2006-01", exchange.Month)
		if parseErr != nil {
			return "", "", fmt.Errorf("el mes debe ser AAAA-MM: %q", exchange.Month)
		}

		date = first.AddDate(0, 1, -1).Format("2006-01-02")
	}

	if _, parseErr := time.Parse("2006-01-02", date); parseErr != nil || !strings.HasPrefix(date, exchange.Month+"-") {
		return "", "", fmt.Errorf("la fecha %q no está en el mes %s", exchange.Date, exchange.Month)
	}

	description = strings.ToUpper(oneLine(exchange.Description))
	if utf8.RuneCountInString(description) > ExchangeDescriptionMax {
		return "", "", fmt.Errorf("la descripción admite hasta %d caracteres", ExchangeDescriptionMax)
	}

	if description == "" {
		description = "CAMBIO DE DIVISAS " + strings.ToUpper(exchange.FromCurrency) + " A " + strings.ToUpper(exchange.ToCurrency)
	}

	return date, description, nil
}

// RecordExchange registra un cambio de divisas en un mes de la plantilla. Como un egreso, no admite sobregiro en la
// moneda entregada: no se puede cambiar más de lo que hay en caja en ese momento.
func (s *Store) RecordExchange(exchange Exchange) (int64, error) {
	date, description, err := checkExchange(exchange)
	if err != nil {
		return 0, err
	}

	if err := s.guardOpen(exchange.Month); err != nil {
		return 0, err
	}

	// El saldo se calcula antes de abrir la transacción: la base usa una sola conexión.
	result, err := s.build(exchange.Month, 0)
	if err != nil {
		return 0, err
	}

	if available := amountIn(result.Closing, exchange.FromCurrency); exchange.From.Cmp(available) > 0 {
		shown := available
		if shown.Sign() < 0 {
			shown = new(big.Rat)
		}

		return 0, fmt.Errorf("%w: hay %s en %s y quiere cambiar %s", ErrNotEnoughFunds,
			shown.FloatString(2), currencyName(exchange.FromCurrency), exchange.From.FloatString(2))
	}

	inserted, err := s.db.Exec(`INSERT INTO exchanges(month, date, from_currency, from_amount, to_currency, to_amount, description)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		exchange.Month, date, exchange.FromCurrency, decimal(exchange.From), exchange.ToCurrency, decimal(exchange.To), description)
	if err != nil {
		return 0, err
	}

	return inserted.LastInsertId()
}

// Exchanges lista los cambios de divisas de un mes, en el orden en que se registraron.
func (s *Store) Exchanges(month string) ([]Exchange, error) {
	rows, err := s.db.Query(`SELECT id, month, date, from_currency, from_amount, to_currency, to_amount, description
		FROM exchanges WHERE month = ? ORDER BY id`, month)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var exchanges []Exchange

	for rows.Next() {
		var (
			exchange   Exchange
			from, to   string
			parseError error
		)

		if err := rows.Scan(&exchange.ID, &exchange.Month, &exchange.Date, &exchange.FromCurrency, &from, &exchange.ToCurrency, &to, &exchange.Description); err != nil {
			return nil, err
		}

		if exchange.From, parseError = engine.ParseAmount(from); parseError != nil {
			return nil, parseError
		}

		if exchange.To, parseError = engine.ParseAmount(to); parseError != nil {
			return nil, parseError
		}

		exchanges = append(exchanges, exchange)
	}

	return exchanges, rows.Err()
}

// DeleteExchange anula un cambio de divisas.
func (s *Store) DeleteExchange(id int64) error {
	if month, err := s.monthOf("exchanges", id); err != nil {
		return err
	} else if month != "" {
		if err := s.guardOpen(month); err != nil {
			return err
		}
	}

	deleted, err := s.db.Exec("DELETE FROM exchanges WHERE id = ?", id)
	if err != nil {
		return err
	}

	if n, _ := deleted.RowsAffected(); n == 0 {
		return fmt.Errorf("no hay un cambio de divisas con el número %d", id)
	}

	return nil
}

// exchangeNet es el efecto de los cambios del mes sobre la caja: baja lo entregado y sube lo recibido, en cada moneda.
func (s *Store) exchangeNet(month string) (accounting.Balance, error) {
	exchanges, err := s.Exchanges(month)
	if err != nil {
		return accounting.Balance{}, err
	}

	net := accounting.Zero()

	for _, exchange := range exchanges {
		net = net.Minus(balanceIn(exchange.FromCurrency, exchange.From)).Plus(balanceIn(exchange.ToCurrency, exchange.To))
	}

	return net, nil
}
