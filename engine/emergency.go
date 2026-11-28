package engine

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
)

// emergencyKeys son las ofrendas que alcanza una emergencia económica: solo los diezmos. Es una regla del
// programa, igual que en v4, y no un dato de cada declaración.
var emergencyKeys = []Key{Diezmos}

// EmergencyKeys son las ofrendas que alcanza una deducción especial.
func EmergencyKeys() []Key { return append([]Key{}, emergencyKeys...) }

var monthShape = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// Emergency es una emergencia económica nacional: de un mes a otro, el porcentaje indicado de lo que los
// niveles elegidos reciben por los diezmos se redirige a la Tesorería Nacional.
type Emergency struct {
	From    string   // AAAA-MM
	To      string   // AAAA-MM
	Percent *big.Rat // 50 es el 50 %
	Levels  []Level  // sector, distrito y región; nunca la nación
	// Name es el nombre con que la Tesorería Nacional la llamó («Emergencia económica»); solo se muestra, no cambia
	// ningún cálculo. Vacío = «Deducción especial».
	Name string
}

// Validate dice si la configuración es coherente.
func (e Emergency) Validate() error {
	if !monthShape.MatchString(e.From) || !monthShape.MatchString(e.To) {
		return fmt.Errorf("los meses de la deducción especial deben ser AAAA-MM: %q a %q", e.From, e.To)
	}

	if e.From > e.To {
		return fmt.Errorf("el mes de fin (%s) no puede ser anterior al de inicio (%s)", e.To, e.From)
	}

	if e.Percent == nil || e.Percent.Sign() <= 0 || e.Percent.Cmp(big.NewRat(100, 1)) > 0 {
		return errors.New("el porcentaje de la deducción especial debe ser mayor que 0 y no pasar de 100")
	}

	if len(e.Levels) == 0 {
		return errors.New("la deducción especial necesita al menos un nivel")
	}

	seen := map[Level]bool{}

	for _, level := range e.Levels {
		if !level.Valid() || level == LevelNation {
			return fmt.Errorf("los niveles de la deducción especial son sector, distrito o región: %q", level)
		}

		if seen[level] {
			return fmt.Errorf("el nivel %s está repetido", level)
		}

		seen[level] = true
	}

	return nil
}

// Covers dice si la emergencia está vigente en el mes y alcanza el nivel.
func (e Emergency) Covers(month string, level Level) bool {
	if month < e.From || month > e.To {
		return false
	}

	for _, covered := range e.Levels {
		if covered == level {
			return true
		}
	}

	return false
}

// EmergencyLine es lo que pasa en un nivel: lo que le corresponde, la parte que se redirige a la nación y lo
// que queda para el nivel. Para el sector, lo redirigido es su aporte propio.
type EmergencyLine struct {
	Level      Level
	Owed       *big.Rat
	Redirected *big.Rat
	Delivered  *big.Rat
}

// EmergencyResult es el efecto de la emergencia en un mes. ToNation es todo lo que se suma a lo que ya
// recibe la nación.
type EmergencyResult struct {
	Lines    []EmergencyLine
	ToNation *big.Rat
}

// Emergency calcula el efecto de una emergencia en el reporte de un mes, en bolívares exactos. Un mes fuera
// de su rango, o sin niveles alcanzados, no cambia nada.
func (r *Report) Emergency(e Emergency, month string) (EmergencyResult, error) {
	result := EmergencyResult{ToNation: new(big.Rat)}

	if err := e.Validate(); err != nil {
		return result, err
	}

	fraction := new(big.Rat).Quo(e.Percent, big.NewRat(100, 1))

	for _, level := range []Level{LevelSector, LevelDistrict, LevelRegion} {
		if !e.Covers(month, level) {
			continue
		}

		covered := new(big.Rat)
		for _, key := range emergencyKeys {
			covered.Add(covered, r.Amount(level, string(key)))
		}

		redirected := new(big.Rat).Mul(covered, fraction)
		owed := new(big.Rat).Set(r.ByLevel[level])

		result.Lines = append(result.Lines, EmergencyLine{
			Level: level, Owed: owed, Redirected: redirected, Delivered: new(big.Rat).Sub(owed, redirected),
		})
		result.ToNation.Add(result.ToNation, redirected)
	}

	return result, nil
}
