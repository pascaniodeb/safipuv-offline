// Package accounting lleva la contabilidad mensual del sector: los asientos de cada mes, el saldo con que cierra y
// la cadena que empuja ese saldo al mes siguiente. Usa solo las cuentas del plan de sector de v4.
package accounting

import (
	"fmt"
	"math/big"
	"sort"
)

// Balance es un saldo en las tres monedas.
type Balance struct {
	VES, USD, COP *big.Rat
}

func zero() Balance { return Balance{new(big.Rat), new(big.Rat), new(big.Rat)} }

func (b Balance) add(other Balance) Balance {
	return Balance{new(big.Rat).Add(b.VES, other.VES), new(big.Rat).Add(b.USD, other.USD), new(big.Rat).Add(b.COP, other.COP)}
}

func (b Balance) sub(other Balance) Balance {
	return Balance{new(big.Rat).Sub(b.VES, other.VES), new(big.Rat).Sub(b.USD, other.USD), new(big.Rat).Sub(b.COP, other.COP)}
}

// Row es una línea de la contabilidad de un mes: lo asentado en una cuenta y el saldo que el libro declaró al
// guardar el mes.
type Row struct {
	Month    string // AAAA-MM
	Kind     string // INGRESO o EGRESO
	Code     string
	Amount   Balance
	Declared Balance
}

// Month es un mes ya sumado.
type Month struct {
	Month    string
	Opening  Balance // I-100: lo que trajo del mes anterior
	Income   Balance // ingresos del mes, sin el saldo anterior
	Expense  Balance
	Closing  Balance // apertura + ingresos - egresos
	Declared Balance // el saldo que el libro guardó
}

// Break es una ruptura de la cadena: algo que no cuadra.
type Break struct {
	Month    string
	Currency string
	What     string
	Expected *big.Rat
	Found    *big.Rat
}

func (b Break) String() string {
	return fmt.Sprintf("%s %s: %s (se esperaba %s y está %s)", b.Month, b.Currency, b.What, b.Expected.FloatString(2), b.Found.FloatString(2))
}

// halfACent es la tolerancia: el libro guarda coma flotante de Excel y aquí se suma exacto.
var halfACent = big.NewRat(1, 200)

const openingCode = "I-100"

func previous(month string) string {
	var year, number int
	if _, err := fmt.Sscanf(month, "%d-%d", &year, &number); err != nil {
		return ""
	}

	if number == 1 {
		return fmt.Sprintf("%04d-12", year-1)
	}

	return fmt.Sprintf("%04d-%02d", year, number-1)
}

// Chain suma cada mes y revisa dos cosas: que el cierre calculado sea el saldo que el libro declaró, y que la
// apertura de un mes sea el saldo declarado del mes anterior. Un mes sin anterior en las filas no se encadena.
func Chain(rows []Row) ([]Month, []Break) {
	grouped := map[string][]Row{}
	for _, row := range rows {
		grouped[row.Month] = append(grouped[row.Month], row)
	}

	names := make([]string, 0, len(grouped))
	for name := range grouped {
		names = append(names, name)
	}

	sort.Strings(names)

	var (
		months []Month
		breaks []Break
		byName = map[string]Month{}
	)

	compare := func(month, what string, expected, found Balance) {
		for _, pair := range []struct {
			currency        string
			expected, found *big.Rat
		}{{"VES", expected.VES, found.VES}, {"USD", expected.USD, found.USD}, {"COP", expected.COP, found.COP}} {
			diff := new(big.Rat).Sub(pair.expected, pair.found)
			if diff.Abs(diff).Cmp(halfACent) > 0 {
				breaks = append(breaks, Break{Month: month, Currency: pair.currency, What: what, Expected: pair.expected, Found: pair.found})
			}
		}
	}

	for _, name := range names {
		month := Month{Month: name, Opening: zero(), Income: zero(), Expense: zero()}
		declared := false

		for _, row := range grouped[name] {
			switch {
			case row.Kind == "INGRESO" && row.Code == openingCode:
				month.Opening = month.Opening.add(row.Amount)
			case row.Kind == "INGRESO":
				month.Income = month.Income.add(row.Amount)
			default:
				month.Expense = month.Expense.add(row.Amount)
			}

			if !declared {
				month.Declared, declared = row.Declared, true
			}
		}

		month.Closing = month.Opening.add(month.Income).sub(month.Expense)

		compare(name, "el cierre calculado no es el saldo que guardó el libro", month.Declared, month.Closing)

		if before, ok := byName[previous(name)]; ok {
			compare(name, "la apertura no es el saldo declarado del mes anterior", before.Declared, month.Opening)
		}

		byName[name] = month
		months = append(months, month)
	}

	return months, breaks
}

// IncomeAccount es la cuenta de ingreso del sector donde v4 asienta, en bruto, cada ofrenda: diezmos I-101, Poder del
// Uno I-102, Sede Nacional I-103, convención (de cualquier nivel) I-104, Única I-105, Campamento I-106 y ABISOP I-109.
// Todo lo demás, incluidas las colectas temporales (Evangelismo, Ofrenda Regional…), va a I-112, Otros ingresos.
func IncomeAccount(key string) string {
	switch key {
	case "diezmos":
		return "I-101"
	case "poder_uno":
		return "I-102"
	case "sede_nacional":
		return "I-103"
	case "convencion":
		return "I-104"
	case "unica_sectorial":
		return "I-105"
	case "camp_retiros":
		return "I-106"
	case "abisop":
		return "I-109"
	default:
		return "I-112"
	}
}

// NewBalance arma un saldo; un valor nil cuenta como cero.
func NewBalance(ves, usd, cop *big.Rat) Balance {
	orZero := func(value *big.Rat) *big.Rat {
		if value == nil {
			return new(big.Rat)
		}

		return value
	}

	return Balance{orZero(ves), orZero(usd), orZero(cop)}
}

// Plus suma dos saldos.
func (b Balance) Plus(other Balance) Balance { return b.add(other) }

// Minus resta dos saldos.
func (b Balance) Minus(other Balance) Balance { return b.sub(other) }

// Zero es el saldo en cero.
func Zero() Balance { return zero() }
