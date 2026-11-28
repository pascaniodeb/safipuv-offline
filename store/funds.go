package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
)

// Fund es una ofrenda con destino: lo que entra por su cuenta de ingreso se queda en caja hasta que sale por su cuenta
// de egreso. No es una contabilidad aparte: el saldo se calcula con los ingresos de los reportes y los egresos
// asentados, a partir del saldo con que el tesorero abrió el fondo.
type Fund struct {
	Name        string
	Label       string
	IncomeCode  string
	ExpenseCode string
}

// Funds son los tres fondos del tesorero: ABISOP, el campamento de retiros y la Única Sectorial (cuyo 50 % se entrega a
// los pastores una vez al año).
var Funds = []Fund{
	{Name: "abisop", Label: "ABISOP", IncomeCode: "I-109", ExpenseCode: "E-124"},
	{Name: "campamento", Label: "CAMPAMENTO DE RETIROS", IncomeCode: "I-106", ExpenseCode: "E-126"},
	{Name: "unica", Label: "ÚNICA SECTORIAL", IncomeCode: "I-105", ExpenseCode: "E-141"},
}

// FundNamed devuelve el fondo con ese nombre (abisop, campamento o unica).
func FundNamed(name string) (Fund, error) {
	name = strings.ToLower(strings.TrimSpace(name))

	for _, fund := range Funds {
		if fund.Name == name {
			return fund, nil
		}
	}

	names := make([]string, len(Funds))
	for i, fund := range Funds {
		names[i] = fund.Name
	}

	return Fund{}, fmt.Errorf("el fondo debe ser %s: %q", strings.Join(names, ", "), name)
}

// ErrNoFundOpening se devuelve al pedir el estado de un fondo sin saldo de apertura: sin él no hay con qué empezar la
// cuenta, y suponer cero ocultaría lo que ya había en caja.
var ErrNoFundOpening = errors.New("el fondo no tiene saldo de apertura: fíjelo con set-fund-opening (con 0 si empieza vacío)")

// ErrFundGap se devuelve cuando falta un mes entre la apertura del fondo y el mes pedido: el saldo se saltaría sus
// movimientos.
var ErrFundGap = errors.New("falta un mes entre la apertura del fondo y el mes pedido")

// SetFundOpening fija el saldo con que arranca un fondo antes de su primer mes. Reemplaza el anterior. Los saldos
// no son negativos.
func (s *Store) SetFundOpening(name, month string, balance accounting.Balance) error {
	fund, err := FundNamed(name)
	if err != nil {
		return err
	}

	if !monthShape.MatchString(month) {
		return fmt.Errorf("el mes debe ser AAAA-MM: %q", month)
	}

	balance = accounting.NewBalance(balance.VES, balance.USD, balance.COP)

	for _, value := range []*big.Rat{balance.VES, balance.USD, balance.COP} {
		if value.Sign() < 0 {
			return errors.New("el saldo de apertura de un fondo no es negativo")
		}
	}

	if err := checkCents(balance, "el saldo de apertura de un fondo"); err != nil {
		return err
	}

	_, err = s.db.Exec(`INSERT INTO fund_openings(fund, month, ves, usd, cop) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(fund) DO UPDATE SET month = excluded.month, ves = excluded.ves, usd = excluded.usd, cop = excluded.cop`,
		fund.Name, month, decimal(balance.VES), decimal(balance.USD), decimal(balance.COP))

	return err
}

// FundMovement es una salida del fondo. De un mes del libro trae su descripción y su referencia (el libro no guardaba
// la fecha); de un mes nuevo, el asiento con su fecha y su concepto.
type FundMovement struct {
	Month     string
	Date      string
	Concept   string
	Reference string
	Amount    accounting.Balance
}

// FundMonth es un mes del fondo: lo que traía, lo que entró, lo que salió y lo que queda. Los saldos están en las
// monedas en que se recibieron y se pagaron; no se convierten.
type FundMonth struct {
	Month     string
	Opening   accounting.Balance
	Received  accounting.Balance
	Sent      accounting.Balance
	Closing   accounting.Balance
	Movements []FundMovement
}

// FundStatement arma el estado de un fondo mes por mes, desde su apertura hasta el mes pedido. El saldo no se arrastra
// por encima de un mes que falte.
func (s *Store) FundStatement(name, to string) ([]FundMonth, error) {
	fund, err := FundNamed(name)
	if err != nil {
		return nil, err
	}

	if !monthShape.MatchString(to) {
		return nil, fmt.Errorf("el mes debe ser AAAA-MM: %q", to)
	}

	var from, ves, usd, cop string

	err = s.db.QueryRow("SELECT month, ves, usd, cop FROM fund_openings WHERE fund = ?", fund.Name).Scan(&from, &ves, &usd, &cop)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNoFundOpening, fund.Name)
	}

	if err != nil {
		return nil, err
	}

	balance, err := parseBalance(ves, usd, cop)
	if err != nil {
		return nil, err
	}

	if to < from {
		return nil, fmt.Errorf("el fondo %s abre en %s: pida un mes desde entonces", fund.Name, from)
	}

	months, err := s.fundMonths(from, to)
	if err != nil {
		return nil, err
	}

	var result []FundMonth

	for _, month := range months {
		received, err := s.fundReceived(fund, month)
		if err != nil {
			return nil, err
		}

		sent, movements, err := s.fundSent(fund, month)
		if err != nil {
			return nil, err
		}

		item := FundMonth{Month: month, Opening: balance, Received: received, Sent: sent, Movements: movements}
		item.Closing = balance.Plus(received).Minus(sent)
		balance = item.Closing
		result = append(result, item)
	}

	return result, nil
}

// fundMonths devuelve los meses de from a to y exige que todos estén guardados.
func (s *Store) fundMonths(from, to string) ([]string, error) {
	rows, err := s.db.Query("SELECT month FROM months WHERE month >= ? AND month <= ?", from, to)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	stored := map[string]bool{}

	for rows.Next() {
		var month string
		if err := rows.Scan(&month); err != nil {
			return nil, err
		}

		stored[month] = true
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	var months []string

	for month := from; month <= to; month = nextMonth(month) {
		if !stored[month] {
			return nil, fmt.Errorf("%w: %s", ErrFundGap, month)
		}

		months = append(months, month)
	}

	return months, nil
}

func nextMonth(month string) string {
	var year, number int
	if _, err := fmt.Sscanf(month, "%d-%d", &year, &number); err != nil {
		return "9999-99"
	}

	if number == 12 {
		return fmt.Sprintf("%04d-01", year+1)
	}

	return fmt.Sprintf("%04d-%02d", year, number+1)
}

// fundReceived suma, en las monedas en que llegaron, lo que entra al fondo en el mes: las ofrendas de los reportes que
// van a su cuenta de ingreso y, en un mes nuevo, lo que el tesorero asentó a mano en esa cuenta (la hoja del mes lo
// suma igual, y el fondo debe dar lo mismo que ella).
func (s *Store) fundReceived(fund Fund, month string) (accounting.Balance, error) {
	received := accounting.Zero()

	rows, err := s.db.Query("SELECT key, currency, amount FROM entries WHERE month = ?", month)
	if err != nil {
		return received, err
	}

	for rows.Next() {
		var key, currency, text string
		if err := rows.Scan(&key, &currency, &text); err != nil {
			_ = rows.Close()

			return received, err
		}

		// Las colectas temporales caen en I-112, Otros ingresos: ningún fondo las recibe.
		if accounting.IncomeAccount(key) != fund.IncomeCode {
			continue
		}

		value, err := engine.ParseAmount(text)
		if err != nil {
			_ = rows.Close()

			return received, err
		}

		received = received.Plus(inCurrency(currency, value))
	}

	// La consulta termina antes de la siguiente: la base usa una sola conexión.
	err = rows.Err()

	_ = rows.Close()

	if err != nil {
		return received, err
	}

	book, err := s.fromBook(month)
	if err != nil || book {
		return received, err
	}

	postings, err := s.Postings(month)
	if err != nil {
		return received, err
	}

	for _, posting := range postings {
		if posting.Code == fund.IncomeCode {
			received = received.Plus(posting.Amount)
		}
	}

	return received, nil
}

func inCurrency(currency string, value *big.Rat) accounting.Balance {
	amount := accounting.Zero()

	switch currency {
	case CurrencyVES:
		amount.VES = value
	case CurrencyUSD:
		amount.USD = value
	case CurrencyCOP:
		amount.COP = value
	}

	return amount
}

// fundSent suma lo que salió del fondo en el mes y lo detalla: de un mes del libro, por sus renglones de contabilidad
// (con el código de v4 al que se traducen); de un mes nuevo, por los asientos de la cuenta de egreso.
func (s *Store) fundSent(fund Fund, month string) (accounting.Balance, []FundMovement, error) {
	sent := accounting.Zero()

	book, err := s.fromBook(month)
	if err != nil {
		return sent, nil, err
	}

	var movements []FundMovement

	if book {
		rows, err := s.db.Query(`SELECT v4_codes, description, reference, ves, usd, cop FROM ledger
			WHERE month = ? AND kind = 'EGRESO' ORDER BY id`, month)
		if err != nil {
			return sent, nil, err
		}

		defer func() { _ = rows.Close() }()

		for rows.Next() {
			var codes, description, reference, ves, usd, cop string
			if err := rows.Scan(&codes, &description, &reference, &ves, &usd, &cop); err != nil {
				return sent, nil, err
			}

			if !hasCode(codes, fund.ExpenseCode) {
				continue
			}

			amount, err := parseBalance(ves, usd, cop)
			if err != nil {
				return sent, nil, err
			}

			sent = sent.Plus(amount)
			movements = append(movements, FundMovement{Month: month, Concept: description, Reference: reference, Amount: amount})
		}

		return sent, movements, rows.Err()
	}

	postings, err := s.Postings(month)
	if err != nil {
		return sent, nil, err
	}

	for _, posting := range postings {
		if posting.Code != fund.ExpenseCode {
			continue
		}

		sent = sent.Plus(posting.Amount)
		movements = append(movements, FundMovement{Month: month, Date: posting.Date, Concept: posting.Concept, Reference: posting.Reference, Amount: posting.Amount})
	}

	return sent, movements, nil
}

// hasCode dice si el código está en la lista separada por comas de los códigos de v4 de un renglón del libro.
func hasCode(list, code string) bool {
	for _, item := range strings.Split(list, ",") {
		if strings.TrimSpace(item) == code {
			return true
		}
	}

	return false
}
