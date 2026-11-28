package store

import (
	"fmt"
	"math/big"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

// MonthOverview resume un mes para la pantalla de inicio: lo que ya trae MonthSummary, más el
// nivel de la convención, si el mes vino del libro (historial), si tiene una emergencia vigente
// y los totales por moneda tal como se recibieron, sin convertir.
type MonthOverview struct {
	MonthSummary
	Convention engine.Level
	FromBook   bool
	Emergency  bool
	// Pastors es cuántos pastores tiene el mes (no cuántas líneas de montos), y HasConvention dice si trae montos de
	// convención: solo entonces el nivel de la convención importa.
	Pastors       int
	HasConvention bool
	VES           *big.Rat
	USD           *big.Rat
	COP           *big.Rat
}

// MonthOverviews lista los meses guardados, del más reciente al más antiguo.
func (s *Store) MonthOverviews() ([]MonthOverview, error) {
	months, err := s.Months()
	if err != nil {
		return nil, err
	}

	overviews := make([]MonthOverview, 0, len(months))

	for _, summary := range months {
		var convention string

		if err := s.db.QueryRow("SELECT convention_level FROM months WHERE month = ?", summary.Month).Scan(&convention); err != nil {
			return nil, err
		}

		// Un mes importado de la plantilla siempre tiene filas en report_rows (plantilla.Read exige
		// al menos un pastor) y uno del libro nunca las tiene (ImportBook lo rechaza si las hay).
		var listed int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM report_rows WHERE month = ?", summary.Month).Scan(&listed); err != nil {
			return nil, err
		}

		overview := MonthOverview{
			MonthSummary: summary,
			Convention:   engine.Level(convention),
			FromBook:     listed == 0,
			VES:          new(big.Rat), USD: new(big.Rat), COP: new(big.Rat),
		}

		// Cuántos pastores tiene el mes: los de la lista de la plantilla o, en un mes del libro, los distintos que entregaron.
		overview.Pastors = listed
		if listed == 0 {
			if err := s.db.QueryRow("SELECT COUNT(DISTINCT pastor) FROM entries WHERE month = ?", summary.Month).Scan(&overview.Pastors); err != nil {
				return nil, err
			}
		}

		rows, err := s.db.Query("SELECT key, currency, amount FROM entries WHERE month = ?", summary.Month)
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

				return nil, fmt.Errorf("monto inválido en las ofrendas de %s: %w", summary.Month, err)
			}

			if engine.Key(key) == engine.Convencion && value.Sign() != 0 {
				overview.HasConvention = true
			}

			switch currency {
			case "ves":
				overview.VES.Add(overview.VES, value)
			case "usd":
				overview.USD.Add(overview.USD, value)
			case "cop":
				overview.COP.Add(overview.COP, value)
			}
		}

		if err := rows.Err(); err != nil {
			_ = rows.Close()

			return nil, err
		}

		_ = rows.Close()

		active, err := s.ActiveEmergency(summary.Month)
		if err != nil {
			return nil, err
		}

		overview.Emergency = active != nil
		overviews = append(overviews, overview)
	}

	for i, j := 0, len(overviews)-1; i < j; i, j = i+1, j-1 {
		overviews[i], overviews[j] = overviews[j], overviews[i]
	}

	return overviews, nil
}
