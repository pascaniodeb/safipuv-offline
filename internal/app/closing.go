package app

import (
	"errors"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// PendingDeduction es lo que todavía se debe a un destino de las deducciones al cerrar el mes.
type PendingDeduction struct {
	Label   string
	Pending accounting.Balance
}

// CloseReview es lo que el tesorero revisa antes de cerrar un mes: el saldo con que cerraría, lo que lo impide y lo
// que conviene mirar. Un mes ya cerrado trae su cierre.
type CloseReview struct {
	Month     string
	Label     string
	Closure   *store.Closure // no es nil si el mes ya está cerrado
	Statement *store.Result  // nil si el mes no tiene saldo de apertura
	NoOpening bool
	Negative  []string // monedas en que el saldo sería negativo: impiden cerrar
	Pending   []PendingDeduction
	Postings  int
	Exchanges int
	Next      *NextMonthView // el mes que abre con este cierre; solo si el mes está cerrado
}

// CanClose dice si el mes se puede cerrar: tiene apertura, no está cerrado y no terminaría en negativo.
func (r *CloseReview) CanClose() bool {
	return r.Closure == nil && !r.NoOpening && len(r.Negative) == 0
}

// ReviewClose arma la revisión de cierre de un mes de la plantilla.
func ReviewClose(db *store.Store, month string) (*CloseReview, error) {
	review := &CloseReview{Month: month, Label: MonthLabel(month)}

	closure, err := db.Closure(month)
	if err != nil {
		return nil, err
	}

	review.Closure = closure

	if closure != nil {
		if review.Next, err = nextAfter(db, closure); err != nil {
			return nil, err
		}
	}

	result, err := db.Statement(month)

	switch {
	case errors.Is(err, store.ErrNoOpening):
		review.NoOpening = true
	case err != nil:
		return nil, err
	default:
		review.Statement = result
		review.Negative = store.NegativeCurrencies(result.Closing)
	}

	if postings, err := db.Postings(month); err != nil {
		return nil, err
	} else {
		review.Postings = len(postings)
	}

	if exchanges, err := db.Exchanges(month); err != nil {
		return nil, err
	} else {
		review.Exchanges = len(exchanges)
	}

	deductions, err := Deductions(db, month)
	if err != nil {
		return nil, err
	}

	for _, destination := range deductions.Destinations {
		pending := destination.Pending
		if pending.VES.Sign() > 0 || pending.USD.Sign() > 0 || pending.COP.Sign() > 0 {
			review.Pending = append(review.Pending, PendingDeduction{Label: destination.Label, Pending: pending})
		}
	}

	return review, nil
}

// NextMonthView es el mes que se abre con el cierre del anterior: su apertura ya es el saldo de cierre. Mientras no
// tenga reportes no existe como mes en la base; al importarlos toma ese saldo solo.
type NextMonthView struct {
	Month      string
	Label      string
	Opening    accounting.Balance
	HasReports bool
}

func nextAfter(db *store.Store, closure *store.Closure) (*NextMonthView, error) {
	next := NextMonth(closure.Month)

	months, err := db.Months()
	if err != nil {
		return nil, err
	}

	view := &NextMonthView{Month: next, Label: MonthLabel(next), Opening: closure.Closing}

	for _, month := range months {
		if month.Month == next {
			view.HasReports = true
		}
	}

	return view, nil
}

// PendingOpening dice qué mes está abierto esperando sus reportes: el siguiente al último mes cerrado, si todavía no se
// importó. Es nil si no hay ningún mes cerrado o si el siguiente ya tiene sus reportes.
func PendingOpening(db *store.Store) (*NextMonthView, error) {
	closed, err := db.ClosedMonths()
	if err != nil {
		return nil, err
	}

	latest := ""

	for month := range closed {
		if month > latest {
			latest = month
		}
	}

	if latest == "" {
		return nil, nil
	}

	closure, err := db.Closure(latest)
	if err != nil || closure == nil {
		return nil, err
	}

	view, err := nextAfter(db, closure)
	if err != nil || view.HasReports {
		return nil, err
	}

	return view, nil
}

// CloseMonth cierra el mes mediante las reglas únicas del almacén.
func CloseMonth(db *store.Store, month string) (*store.Closure, error) {
	return db.CloseMonth(month)
}

// ReopenMonth reabre un mes cerrado mediante las reglas únicas del almacén.
func ReopenMonth(db *store.Store, month string) error {
	return db.ReopenMonth(month)
}
