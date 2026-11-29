package store

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/contabilidad"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

var (
	// ErrBookMonth se devuelve al pedir la hoja de un mes que vino del libro: su contabilidad se escribió a mano allá
	// y la cuenta I-105 mezclaba dos cuentas de v4, así que no se reconstruye.
	ErrBookMonth = errors.New("el mes vino del libro del tesorero: su contabilidad no se reconstruye")
	// ErrNoOpening se devuelve cuando no hay con qué abrir el mes.
	ErrNoOpening = errors.New("el mes no tiene saldo de apertura: fíjelo con set-opening o cargue el mes anterior")
)

// Posting es un asiento que el tesorero registra a mano: un egreso o un ingreso que no sale de los reportes. Date
// (AAAA-MM-DD) y Concept son opcionales; Reference es el número del comprobante o de la transferencia.
type Posting struct {
	ID        int64
	Month     string
	Date      string
	Code      string
	Concept   string
	Reference string
	Amount    accounting.Balance
}

func postingText(concept, reference string) string {
	switch {
	case concept != "" && reference != "":
		return concept + " (ref. " + reference + ")"
	case concept != "":
		return concept
	default:
		return reference
	}
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func isPostable(code string) bool {
	if code == "I-100" {
		return false // la apertura no se asienta: sale del mes anterior o se fija con SetOpening
	}

	for _, known := range legacy.V4SectorCodes() {
		if known == code {
			return true
		}
	}

	return false
}

// ErrDateOutsideMonth se devuelve cuando la fecha de un asiento no cae en el mes en que se asienta.
var ErrDateOutsideMonth = errors.New("la fecha del asiento no está en su mes")

// cleanPosting es un asiento ya validado y normalizado, listo para guardarse.
type cleanPosting struct {
	month, code, concept, reference string
	date                            any
	amount                          accounting.Balance
}

// checkPosting valida un asiento con todas las reglas del almacén y lo deja normalizado. No escribe nada.
func (s *Store) checkPosting(posting Posting) (cleanPosting, error) {
	code := strings.ToUpper(strings.TrimSpace(posting.Code))
	if !isPostable(code) {
		return cleanPosting{}, fmt.Errorf("la cuenta %q no se puede asentar: use una del plan de cuentas (I-101 a I-112 o E-121 a E-142)", code)
	}

	amount := posting.Amount

	for _, value := range []*big.Rat{amount.VES, amount.USD, amount.COP} {
		if value != nil && value.Sign() < 0 {
			return cleanPosting{}, errors.New("un asiento no lleva montos negativos")
		}
	}

	amount = accounting.NewBalance(amount.VES, amount.USD, amount.COP)
	if amount.VES.Sign() == 0 && amount.USD.Sign() == 0 && amount.COP.Sign() == 0 {
		return cleanPosting{}, errors.New("el asiento no trae ningún monto")
	}

	if err := checkCents(amount, "un asiento"); err != nil {
		return cleanPosting{}, err
	}

	date := strings.TrimSpace(posting.Date)

	var posted any

	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return cleanPosting{}, fmt.Errorf("la fecha debe ser AAAA-MM-DD y real: %q", date)
		}

		if !strings.HasPrefix(date, posting.Month+"-") {
			return cleanPosting{}, fmt.Errorf("%w: %s no es de %s", ErrDateOutsideMonth, date, posting.Month)
		}

		posted = date
	}

	var exists int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM months WHERE month = ?", posting.Month).Scan(&exists); err != nil {
		return cleanPosting{}, err
	}

	if exists == 0 {
		return cleanPosting{}, fmt.Errorf("%w: %s", ErrNoMonth, posting.Month)
	}

	if book, err := s.fromBook(posting.Month); err != nil {
		return cleanPosting{}, err
	} else if book {
		return cleanPosting{}, fmt.Errorf("%w: %s", ErrBookMonth, posting.Month)
	}

	return cleanPosting{month: posting.Month, code: code, concept: oneLine(posting.Concept), reference: oneLine(posting.Reference), date: posted, amount: amount}, nil
}

const insertPosting = "INSERT INTO postings(month, posted_on, code, concept, reference, ves, usd, cop, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"

func (c cleanPosting) args() []any {
	return []any{c.month, c.date, c.code, c.concept, c.reference, decimal(c.amount.VES), decimal(c.amount.USD), decimal(c.amount.COP), time.Now().UTC().Format(time.RFC3339)}
}

// PostEntry registra un asiento del mes. Solo cuentas del plan de sector de v4, nunca la apertura, sin montos
// negativos y nunca en un mes del libro (su contabilidad se escribió allá y no se reconstruye). Si trae fecha, debe
// ser una fecha real dentro del mes.
func (s *Store) PostEntry(posting Posting) (int64, error) {
	if err := s.guardOpen(posting.Month); err != nil {
		return 0, err
	}

	clean, err := s.checkPosting(posting)
	if err != nil {
		return 0, err
	}

	result, err := s.db.Exec(insertPosting, clean.args()...)
	if err != nil {
		return 0, err
	}

	return result.LastInsertId()
}

// PostingError dice cuál asiento de una carga falló (posición desde 0) y por qué.
type PostingError struct {
	Index int
	Err   error
}

func (e *PostingError) Error() string { return e.Err.Error() }
func (e *PostingError) Unwrap() error { return e.Err }

// CheckEntries valida varios asientos con las mismas reglas de PostEntry, sin guardar nada, y devuelve el error de cada
// uno que falla (por su posición desde 0). Sirve para decirle al tesorero todos los problemas de una carga a la vez.
func (s *Store) CheckEntries(postings []Posting) map[int]error {
	problems := map[int]error{}

	for i, posting := range postings {
		if _, err := s.checkPosting(posting); err != nil {
			problems[i] = err
		}
	}

	return problems
}

// PostEntries registra varios asientos todo o nada: si uno falla, ninguno se guarda y el error dice cuál.
func (s *Store) PostEntries(postings []Posting) ([]int64, error) {
	for _, posting := range postings {
		if err := s.guardOpen(posting.Month); err != nil {
			return nil, err
		}
	}

	cleaned := make([]cleanPosting, len(postings))

	for i, posting := range postings {
		clean, err := s.checkPosting(posting)
		if err != nil {
			return nil, &PostingError{Index: i, Err: err}
		}

		cleaned[i] = clean
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}

	defer func() { _ = tx.Rollback() }()

	ids := make([]int64, 0, len(cleaned))

	for i, clean := range cleaned {
		result, err := tx.Exec(insertPosting, clean.args()...)
		if err != nil {
			return nil, &PostingError{Index: i, Err: err}
		}

		id, err := result.LastInsertId()
		if err != nil {
			return nil, err
		}

		ids = append(ids, id)
	}

	return ids, tx.Commit()
}

// Postings lista los asientos que el tesorero registró en un mes, en el orden en que los hizo.
func (s *Store) Postings(month string) ([]Posting, error) {
	rows, err := s.db.Query(`SELECT id, month, COALESCE(posted_on, ''), code, concept, reference, ves, usd, cop
		FROM postings WHERE month = ? ORDER BY id`, month)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var postings []Posting

	for rows.Next() {
		var posting Posting

		var ves, usd, cop string
		if err := rows.Scan(&posting.ID, &posting.Month, &posting.Date, &posting.Code, &posting.Concept, &posting.Reference, &ves, &usd, &cop); err != nil {
			return nil, err
		}

		if posting.Amount, err = parseBalance(ves, usd, cop); err != nil {
			return nil, err
		}

		postings = append(postings, posting)
	}

	return postings, rows.Err()
}

// Unpost quita un asiento registrado a mano.
func (s *Store) Unpost(id int64) error {
	if month, err := s.monthOf("postings", id); err != nil {
		return err
	} else if month != "" {
		if err := s.guardOpen(month); err != nil {
			return err
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	// Un asiento que fue el pago de una deducción se lleva sus renglones: la deuda vuelve a quedar pendiente.
	if _, err := tx.Exec("DELETE FROM deduction_payments WHERE posting_id = ?", id); err != nil {
		return err
	}

	result, err := tx.Exec("DELETE FROM postings WHERE id = ?", id)
	if err != nil {
		return err
	}

	if changed, _ := result.RowsAffected(); changed == 0 {
		return fmt.Errorf("no hay un asiento con el número %d", id)
	}

	return tx.Commit()
}

// SetOpening fija el saldo de apertura de un mes: el primero que se lleva, o cuando se empieza desde un saldo contado.
func (s *Store) SetOpening(month string, balance accounting.Balance) error {
	balance = accounting.NewBalance(balance.VES, balance.USD, balance.COP)

	if err := s.guardOpen(month); err != nil {
		return err
	}

	var exists int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM months WHERE month = ?", month).Scan(&exists); err != nil {
		return err
	}

	if exists == 0 {
		return fmt.Errorf("%w: %s", ErrNoMonth, month)
	}

	if book, err := s.fromBook(month); err != nil {
		return err
	} else if book {
		return fmt.Errorf("%w: %s", ErrBookMonth, month)
	}

	_, err := s.db.Exec(`INSERT INTO openings(month, ves, usd, cop) VALUES (?, ?, ?, ?)
		ON CONFLICT(month) DO UPDATE SET ves = excluded.ves, usd = excluded.usd, cop = excluded.cop`,
		month, decimal(balance.VES), decimal(balance.USD), decimal(balance.COP))

	return err
}

// Result es la contabilidad de un mes ya armada.
type Result struct {
	Statement contabilidad.Statement
	Opening   accounting.Balance
	Income    accounting.Balance // sin la apertura
	Expense   accounting.Balance
	Exchange  accounting.Balance // efecto neto de los cambios de divisas: baja lo entregado, sube lo recibido
	Closing   accounting.Balance
}

// exchangeAccount es la cuenta de la hoja donde el efecto de los cambios de divisas va con su signo, como en v4.
const exchangeAccount = "I-112"

// fromBook dice si el mes vino del libro del tesorero: trae contabilidad del libro o, aunque el libro no la tuviera,
// entradas suyas. Sus meses se importan como historia y se reemplazan al reimportar el libro.
func (s *Store) fromBook(month string) (bool, error) {
	var count int
	if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM ledger WHERE month = ?) + (SELECT COUNT(*) FROM entries WHERE month = ? AND source = 'libro')`,
		month, month).Scan(&count); err != nil {
		return false, err
	}

	return count > 0, nil
}

// checkCents rechaza un monto con más de dos decimales: la plata se asienta a centavos.
func checkCents(balance accounting.Balance, what string) error {
	for _, value := range []*big.Rat{balance.VES, balance.USD, balance.COP} {
		if cents(value).Cmp(value) != 0 {
			return fmt.Errorf("%s no lleva más de dos decimales: %s", what, value.FloatString(4))
		}
	}

	return nil
}

// opening es la apertura de un mes: la que se fijó, o el cierre del mes anterior.
func (s *Store) opening(month string, depth int) (accounting.Balance, error) {
	var ves, usd, cop string

	row := s.db.QueryRow("SELECT ves, usd, cop FROM openings WHERE month = ?", month)
	if err := row.Scan(&ves, &usd, &cop); err == nil {
		return parseBalance(ves, usd, cop)
	}

	if depth > 120 {
		return accounting.Balance{}, ErrNoOpening
	}

	before := previousMonth(month)

	bookRows, err := s.Ledger()
	if err != nil {
		return accounting.Balance{}, err
	}

	for _, item := range func() []accounting.Month { months, _ := accounting.Chain(bookRows); return months }() {
		if item.Month == before {
			return item.Declared, nil // el saldo con que el tesorero cerró el mes del libro
		}
	}

	var exists int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM months WHERE month = ?", before).Scan(&exists); err != nil {
		return accounting.Balance{}, err
	}

	if exists == 0 {
		return accounting.Balance{}, fmt.Errorf("%w (%s)", ErrNoOpening, month)
	}

	previous, err := s.build(before, depth+1)
	if err != nil {
		return accounting.Balance{}, err
	}

	return previous.Closing, nil
}

func previousMonth(month string) string {
	var year, number int
	if _, err := fmt.Sscanf(month, "%d-%d", &year, &number); err != nil {
		return ""
	}

	if number == 1 {
		return fmt.Sprintf("%04d-12", year-1)
	}

	return fmt.Sprintf("%04d-%02d", year, number-1)
}

func parseBalance(ves, usd, cop string) (accounting.Balance, error) {
	var values [3]*big.Rat

	for i, text := range []string{ves, usd, cop} {
		value, err := engine.ParseAmount(text)
		if err != nil {
			return accounting.Balance{}, err
		}

		values[i] = value
	}

	return accounting.NewBalance(values[0], values[1], values[2]), nil
}

// Statement arma la contabilidad de un mes: la apertura, los ingresos de los reportes (en bruto, por su cuenta de v4,
// en la moneda en que se recibieron), lo que el tesorero asentó a mano y el saldo con que cierra.
func (s *Store) Statement(month string) (*Result, error) {
	return s.build(month, 0)
}

func (s *Store) build(month string, depth int) (*Result, error) {
	var exists int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM months WHERE month = ?", month).Scan(&exists); err != nil {
		return nil, err
	}

	if exists == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNoMonth, month)
	}

	if book, err := s.fromBook(month); err != nil {
		return nil, err
	} else if book {
		return nil, fmt.Errorf("%w: %s", ErrBookMonth, month)
	}

	opening, err := s.opening(month, depth)
	if err != nil {
		return nil, err
	}

	type pair struct {
		balance   accounting.Balance
		reference []string
	}

	lines := map[string]*pair{}
	add := func(code, reference string, amount accounting.Balance) {
		if lines[code] == nil {
			lines[code] = &pair{balance: accounting.Zero()}
		}

		lines[code].balance = lines[code].balance.Plus(amount)

		if reference != "" {
			lines[code].reference = append(lines[code].reference, reference)
		}
	}

	rows, err := s.db.Query("SELECT key, currency, amount FROM entries WHERE month = ?", month)
	if err != nil {
		return nil, err
	}

	for rows.Next() {
		var key, currency, text string
		if err := rows.Scan(&key, &currency, &text); err != nil {
			_ = rows.Close()

			return nil, err
		}

		value, err := engine.ParseAmount(text)
		if err != nil {
			_ = rows.Close()

			return nil, err
		}

		amount := accounting.NewBalance(nil, nil, nil)
		switch currency {
		case "ves":
			amount.VES = value
		case "usd":
			amount.USD = value
		case "cop":
			amount.COP = value
		}

		add(accounting.IncomeAccount(key), "", amount)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	_ = rows.Close()

	posted, err := s.db.Query("SELECT code, concept, reference, ves, usd, cop FROM postings WHERE month = ? ORDER BY id", month)
	if err != nil {
		return nil, err
	}

	for posted.Next() {
		var code, concept, reference, ves, usd, cop string
		if err := posted.Scan(&code, &concept, &reference, &ves, &usd, &cop); err != nil {
			_ = posted.Close()

			return nil, err
		}

		amount, err := parseBalance(ves, usd, cop)
		if err != nil {
			_ = posted.Close()

			return nil, err
		}

		add(code, postingText(concept, reference), amount)
	}

	if err := posted.Err(); err != nil {
		return nil, err
	}

	_ = posted.Close()

	result := &Result{Opening: opening, Income: accounting.Zero(), Expense: accounting.Zero()}
	result.Statement.Lines = append(result.Statement.Lines, contabilidad.Line{Code: "I-100", Reference: "-", VES: opening.VES, USD: opening.USD, COP: opening.COP})

	codes := make([]string, 0, len(lines))
	for code := range lines {
		codes = append(codes, code)
	}

	sort.Strings(codes)

	for _, code := range codes {
		entry := lines[code]
		line := contabilidad.Line{Code: code, Reference: strings.Join(entry.reference, "; "), VES: entry.balance.VES, USD: entry.balance.USD, COP: entry.balance.COP}
		result.Statement.Lines = append(result.Statement.Lines, line)

		if strings.HasPrefix(code, "I-") {
			result.Income = result.Income.Plus(entry.balance)
		} else {
			result.Expense = result.Expense.Plus(entry.balance)
		}
	}

	exchange, err := s.exchangeNet(month)
	if err != nil {
		return nil, err
	}

	result.Exchange = exchange
	result.foldExchange(exchange)
	result.Closing = opening.Plus(result.Income).Plus(exchange).Minus(result.Expense)

	var year, number int
	if _, err := fmt.Sscanf(month, "%d-%d", &year, &number); err == nil {
		result.Statement.From = time.Date(year, time.Month(number), 1, 0, 0, 0, 0, time.UTC)
		result.Statement.To = result.Statement.From.AddDate(0, 1, -1)
	}

	return result, nil
}

// foldExchange pone el efecto de los cambios de divisas en la hoja, con su signo, dentro de la cuenta de otros ingresos:
// así la hoja oficial (que no tiene una fila aparte) cuadra con el mismo saldo de cierre.
func (r *Result) foldExchange(net accounting.Balance) {
	if net.VES.Sign() == 0 && net.USD.Sign() == 0 && net.COP.Sign() == 0 {
		return
	}

	for i := range r.Statement.Lines {
		line := &r.Statement.Lines[i]
		if line.Code != exchangeAccount {
			continue
		}

		sum := accounting.NewBalance(line.VES, line.USD, line.COP).Plus(net)
		line.VES, line.USD, line.COP = sum.VES, sum.USD, sum.COP
		line.Reference = strings.TrimSpace(line.Reference + "; INCLUYE CAMBIO DE DIVISAS")
		line.Reference = strings.TrimPrefix(line.Reference, "; ")

		return
	}

	r.Statement.Lines = append(r.Statement.Lines, contabilidad.Line{Code: exchangeAccount, Reference: "CAMBIO DE DIVISAS", VES: net.VES, USD: net.USD, COP: net.COP})
}
