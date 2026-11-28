package app

import (
	"errors"
	"math/big"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// dashboardMonths es cuántos meses recientes muestra el panel.
const dashboardMonths = 12

// DashboardMonth es un mes del panel: lo que entró, lo que salió y el saldo con que cerró, en una moneda.
type DashboardMonth struct {
	Month, Label             string
	Income, Expense, Closing *big.Rat
	FromBook                 bool
}

// DashboardView es el panel de ingresos, egresos y saldo de los últimos meses, en una sola moneda (nunca se mezclan).
type DashboardView struct {
	Currency     string           // ves, usd o cop
	Months       []DashboardMonth // del más antiguo al más reciente
	TotalIncome  *big.Rat
	TotalExpense *big.Rat
	Closing      *big.Rat // el saldo al cierre del último mes
	BestIncome   *DashboardMonth
	BestExpense  *DashboardMonth
}

// Currencies son las monedas del panel, en el orden en que se ofrecen.
var Currencies = []string{"ves", "usd", "cop"}

func pick(balance accounting.Balance, currency string) *big.Rat {
	switch currency {
	case "usd":
		return balance.USD
	case "cop":
		return balance.COP
	default:
		return balance.VES
	}
}

// Dashboard arma el panel con la misma contabilidad de todas las pantallas: los meses del libro salen de la cadena y
// los de la plantilla, del estado de cuenta del mes. Un mes sin saldo de apertura no se puede calcular y se omite.
func Dashboard(db *store.Store, currency string) (*DashboardView, error) {
	if currency != "usd" && currency != "cop" {
		currency = "ves"
	}

	overviews, err := db.MonthOverviews() // del más reciente al más antiguo
	if err != nil {
		return nil, err
	}

	rows, err := db.Ledger()
	if err != nil {
		return nil, err
	}

	chain, _ := accounting.Chain(rows)
	fromChain := map[string]accounting.Month{}

	for _, month := range chain {
		fromChain[month.Month] = month
	}

	view := &DashboardView{Currency: currency, TotalIncome: new(big.Rat), TotalExpense: new(big.Rat)}

	// Se recorre del más reciente al más antiguo hasta juntar los meses del panel, y al final se da vuelta.
	for _, overview := range overviews {
		if len(view.Months) == dashboardMonths {
			break
		}

		item := DashboardMonth{Month: overview.Month, Label: MonthLabel(overview.Month), FromBook: overview.FromBook}

		if overview.FromBook {
			month, ok := fromChain[overview.Month]
			if !ok {
				continue
			}

			item.Income, item.Expense, item.Closing = pick(month.Income, currency), pick(month.Expense, currency), pick(month.Closing, currency)
		} else {
			result, err := db.Statement(overview.Month)
			if err != nil {
				if errors.Is(err, store.ErrNoOpening) {
					continue
				}

				return nil, err
			}

			item.Income, item.Expense, item.Closing = pick(result.Income, currency), pick(result.Expense, currency), pick(result.Closing, currency)
		}

		view.Months = append(view.Months, item)
	}

	for i, j := 0, len(view.Months)-1; i < j; i, j = i+1, j-1 {
		view.Months[i], view.Months[j] = view.Months[j], view.Months[i]
	}

	for i := range view.Months {
		month := &view.Months[i]
		view.TotalIncome = new(big.Rat).Add(view.TotalIncome, month.Income)
		view.TotalExpense = new(big.Rat).Add(view.TotalExpense, month.Expense)

		if view.BestIncome == nil || month.Income.Cmp(view.BestIncome.Income) > 0 {
			view.BestIncome = month
		}

		if view.BestExpense == nil || month.Expense.Cmp(view.BestExpense.Expense) > 0 {
			view.BestExpense = month
		}
	}

	if n := len(view.Months); n > 0 {
		view.Closing = view.Months[n-1].Closing
	}

	return view, nil
}
