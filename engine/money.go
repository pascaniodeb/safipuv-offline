package engine

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// ErrMissingRate se devuelve cuando hay que convertir una moneda y el mes no trae su tasa. El libro
// anterior ponía las dos tasas en 1 y seguía calculando sin avisar; aquí no se calcula.
var ErrMissingRate = errors.New("falta la tasa del mes")

// Amounts es lo recibido en las tres monedas. Un valor nil cuenta como cero.
type Amounts struct {
	VES *big.Rat
	USD *big.Rat
	COP *big.Rat
}

// Rates son las dos tasas del mes. USD son bolívares por dólar; COP son pesos por bolívar.
type Rates struct {
	USD *big.Rat
	COP *big.Rat
}

// ParseAmount lee un monto escrito con punto decimal. Vacío o «-» es cero.
func ParseAmount(text string) (*big.Rat, error) {
	text = strings.TrimSpace(text)
	if text == "" || text == "-" {
		return new(big.Rat), nil
	}

	value, ok := new(big.Rat).SetString(text)
	if !ok {
		return nil, fmt.Errorf("monto inválido: %q", text)
	}

	return value, nil
}

// MustAmount es ParseAmount para datos fijos de prueba.
func MustAmount(text string) *big.Rat {
	value, err := ParseAmount(text)
	if err != nil {
		panic(err)
	}

	return value
}

func orZero(x *big.Rat) *big.Rat {
	if x == nil {
		return new(big.Rat)
	}

	return x
}

func positive(x *big.Rat) bool {
	return x != nil && x.Sign() > 0
}

// ToVES lleva lo recibido a bolívares: lo recibido en bolívares, más los dólares por la tasa del
// dólar, más los pesos divididos entre la tasa de pesos. Si hay dólares o pesos y falta su tasa,
// devuelve ErrMissingRate.
func (r Rates) ToVES(a Amounts) (*big.Rat, error) {
	total := new(big.Rat).Set(orZero(a.VES))

	if orZero(a.USD).Sign() != 0 {
		if !positive(r.USD) {
			return nil, fmt.Errorf("%w: dólares", ErrMissingRate)
		}

		total.Add(total, new(big.Rat).Mul(a.USD, r.USD))
	}

	if orZero(a.COP).Sign() != 0 {
		if !positive(r.COP) {
			return nil, fmt.Errorf("%w: pesos", ErrMissingRate)
		}

		total.Add(total, new(big.Rat).Quo(a.COP, r.COP))
	}

	return total, nil
}

// InUSD expresa un monto en bolívares como dólares.
func (r Rates) InUSD(ves *big.Rat) (*big.Rat, error) {
	if !positive(r.USD) {
		return nil, fmt.Errorf("%w: dólares", ErrMissingRate)
	}

	return new(big.Rat).Quo(ves, r.USD), nil
}

// InCOP expresa un monto en bolívares como pesos.
func (r Rates) InCOP(ves *big.Rat) (*big.Rat, error) {
	if !positive(r.COP) {
		return nil, fmt.Errorf("%w: pesos", ErrMissingRate)
	}

	return new(big.Rat).Mul(ves, r.COP), nil
}

// Format2 escribe un monto con dos decimales, redondeando la mitad hacia afuera del cero.
func Format2(x *big.Rat) string {
	return orZero(x).FloatString(2)
}

// FormatVE escribe un monto con dos decimales en formato venezolano: punto de miles y coma
// decimal (1.234,56). Redondea igual que Format2.
func FormatVE(x *big.Rat) string {
	text := orZero(x).FloatString(2)
	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")

	integer, fraction := text[:len(text)-3], text[len(text)-2:]

	var groups []string
	for len(integer) > 3 {
		groups = append([]string{integer[len(integer)-3:]}, groups...)
		integer = integer[:len(integer)-3]
	}

	groups = append([]string{integer}, groups...)

	result := strings.Join(groups, ".") + "," + fraction
	if negative {
		return "-" + result
	}

	return result
}
