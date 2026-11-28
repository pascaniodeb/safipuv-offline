package engine

import (
	"fmt"
	"math/big"
)

// Row identifica a un pastor del reporte. Se encuentra por ID (la cédula), nunca por su nombre.
type Row struct {
	ID     string
	Pastor string
	Church string
}

// Entry es lo recibido de una ofrenda de un pastor, en las monedas en que llegó.
type Entry struct {
	RowID    string
	Offering Key
	Amounts  Amounts
}

// Config son las tasas y las decisiones del mes.
type Config struct {
	Rates Rates
	Rules Rules
}

// RowResult es la fila de un pastor ya convertida a bolívares. Total suma las diez columnas.
type RowResult struct {
	Row
	Cells map[Key]*big.Rat
	Total *big.Rat
}

// Report es el reporte mensual: cada pastor en bolívares, los totales por ofrenda y el reparto entre
// los cuatro niveles. Todos los montos son bolívares exactos.
type Report struct {
	Config  Config
	Keys    []Key
	Rows    []RowResult
	Totals  map[Key]*big.Rat
	Grand   *big.Rat
	Parts   []Part
	ByLevel map[Level]*big.Rat
}

// Build calcula el reporte. A diferencia del libro anterior, nada se descarta en silencio: una entrada
// de un pastor que no está en la lista, una ofrenda desconocida o una moneda sin tasa son errores.
func Build(cfg Config, rows []Row, entries []Entry) (*Report, error) {
	used := map[Key]bool{}

	for key := range cfg.Rules.Temporaries {
		used[key] = true
	}

	for n, entry := range entries {
		if !entry.Offering.Known() {
			return nil, fmt.Errorf("la entrada %d es de una ofrenda desconocida: %q", n+1, entry.Offering)
		}

		used[entry.Offering] = true
	}

	keys := orderOf(used)
	index := make(map[string]int, len(rows))
	results := make([]RowResult, len(rows))

	for i, row := range rows {
		if row.ID == "" {
			return nil, fmt.Errorf("la fila %d no tiene ID", i+1)
		}

		if _, duplicated := index[row.ID]; duplicated {
			return nil, fmt.Errorf("el pastor %q aparece dos veces", row.ID)
		}

		index[row.ID] = i
		results[i] = RowResult{Row: row, Cells: make(map[Key]*big.Rat, len(keys)), Total: new(big.Rat)}

		for _, key := range keys {
			results[i].Cells[key] = new(big.Rat)
		}
	}

	for n, entry := range entries {
		i, ok := index[entry.RowID]
		if !ok {
			return nil, fmt.Errorf("la entrada %d es de un pastor que no está en la lista: %q", n+1, entry.RowID)
		}

		ves, err := cfg.Rates.ToVES(entry.Amounts)
		if err != nil {
			return nil, fmt.Errorf("la entrada %d (%s, %s): %w", n+1, entry.RowID, entry.Offering.Label(), err)
		}

		results[i].Cells[entry.Offering].Add(results[i].Cells[entry.Offering], ves)
		results[i].Total.Add(results[i].Total, ves)
	}

	report := &Report{
		Config:  cfg,
		Rows:    results,
		Keys:    keys,
		Totals:  make(map[Key]*big.Rat, len(keys)),
		Grand:   new(big.Rat),
		ByLevel: make(map[Level]*big.Rat, len(Levels())),
	}

	for _, level := range Levels() {
		report.ByLevel[level] = new(big.Rat)
	}

	for _, key := range keys {
		total := new(big.Rat)
		for _, row := range results {
			total.Add(total, row.Cells[key])
		}

		report.Totals[key] = total
		report.Grand.Add(report.Grand, total)

		if total.Sign() == 0 {
			continue
		}

		parts, err := Distribute(key, total, cfg.Rules)
		if err != nil {
			return nil, err
		}

		for _, part := range parts {
			report.Parts = append(report.Parts, part)
			report.ByLevel[part.Level].Add(report.ByLevel[part.Level], part.Amount)
		}
	}

	return report, nil
}

// Amount es lo que llega a un nivel por un concepto; cero si no llega nada.
func (r *Report) Amount(level Level, concept string) *big.Rat {
	sum := new(big.Rat)

	for _, part := range r.Parts {
		if part.Level == level && part.Concept == concept {
			sum.Add(sum, part.Amount)
		}
	}

	return sum
}
