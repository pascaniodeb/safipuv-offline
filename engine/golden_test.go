package engine

import (
	"encoding/json"
	"math/big"
	"os"
	"testing"
)

// La prueba de conformidad: el motor debe dar lo mismo que la hoja REPORTE MENSUAL del libro del
// tesorero. Los datos reales no están en el repositorio: se genera el archivo con
// tools/extract_golden.py y se indica con SAFIPUV_GOLDEN=ruta/al/mes.json. Sin esa variable la prueba
// se omite.

type goldenFile struct {
	Month           string            `json:"month"`
	RatesRaw        map[string]string `json:"rates"`
	ConventionLevel string            `json:"convention_level"`
	Temporaries     map[string]struct {
		Name  string `json:"name"`
		Level string `json:"level"`
	} `json:"temporaries"`
	Rows    []struct{ ID string } `json:"rows"`
	Entries []struct {
		Row      string `json:"row"`
		Offering string `json:"offering"`
		Currency string `json:"currency"`
		Amount   string `json:"amount"`
	} `json:"entries"`
	Expected struct {
		Cells  map[string]map[string]string `json:"cells"`
		Totals map[string]string            `json:"totals"`
		Grand  string                       `json:"grand"`
		Levels map[string]string            `json:"levels"`
		Parts  map[string]string            `json:"parts"`
	} `json:"expected"`
}

// halfACent es la tolerancia: Excel trabaja en coma flotante y el motor en fracciones exactas.
var halfACent = big.NewRat(1, 200)

func near(got *big.Rat, want string) (bool, *big.Rat) {
	diff := new(big.Rat).Sub(got, rat(want))
	diff.Abs(diff)

	return diff.Cmp(halfACent) <= 0, diff
}

func TestGoldenMonthMatchesTheTreasurersSheet(t *testing.T) {
	path := os.Getenv("SAFIPUV_GOLDEN")
	if path == "" {
		t.Skip("SAFIPUV_GOLDEN no está definida: prueba de conformidad omitida")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var golden goldenFile
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Rates: Rates{USD: rat(golden.RatesRaw["usd"]), COP: rat(golden.RatesRaw["cop"])},
		Rules: Rules{ConventionLevel: Level(golden.ConventionLevel), Temporaries: map[Key]Temporary{}},
	}

	for key, temporary := range golden.Temporaries {
		cfg.Rules.Temporaries[Key(key)] = Temporary{Name: temporary.Name, Level: Level(temporary.Level)}
	}

	rows := make([]Row, len(golden.Rows))
	for i, row := range golden.Rows {
		rows[i] = Row{ID: row.ID}
	}

	// Cada línea del historial llega en su moneda; las de un mismo pastor y ofrenda se juntan.
	type slot struct {
		row      string
		offering Key
	}

	merged := map[slot]*Amounts{}
	order := []slot{}

	for _, entry := range golden.Entries {
		key := slot{entry.Row, Key(entry.Offering)}
		if merged[key] == nil {
			merged[key] = &Amounts{}
			order = append(order, key)
		}

		switch entry.Currency {
		case "ves":
			merged[key].VES = sum(merged[key].VES, entry.Amount)
		case "usd":
			merged[key].USD = sum(merged[key].USD, entry.Amount)
		case "cop":
			merged[key].COP = sum(merged[key].COP, entry.Amount)
		default:
			t.Fatalf("moneda desconocida: %s", entry.Currency)
		}
	}

	entries := make([]Entry, 0, len(order))
	for _, key := range order {
		entries = append(entries, Entry{RowID: key.row, Offering: key.offering, Amounts: *merged[key]})
	}

	report, err := Build(cfg, rows, entries)
	if err != nil {
		t.Fatal(err)
	}

	compared, bad := 0, 0
	check := func(label string, got *big.Rat, want string) {
		compared++

		if ok, diff := near(got, want); !ok {
			bad++

			if bad <= 12 {
				t.Errorf("%s: la hoja dice %s y el motor %s (diferencia %s)", label, want, got.FloatString(4), diff.FloatString(6))
			}
		}
	}

	for _, row := range report.Rows {
		for key, want := range golden.Expected.Cells[row.ID] {
			check(row.ID+"/"+key, row.Cells[Key(key)], want)
		}
	}

	for key, want := range golden.Expected.Totals {
		check("total "+key, report.Totals[Key(key)], want)
	}

	check("total general", report.Grand, golden.Expected.Grand)

	for level, want := range golden.Expected.Levels {
		check("nivel "+level, report.ByLevel[Level(level)], want)
	}

	for part, want := range golden.Expected.Parts {
		level, concept := part[:indexOf(part, '/')], part[indexOf(part, '/')+1:]
		check("parte "+part, report.Amount(Level(level), concept), want)
	}

	t.Logf("%s: %d valores comparados contra la hoja, %d diferencias", golden.Month, compared, bad)
}

// sum acumula un monto del historial: si dos líneas caen en la misma celda, la hoja las suma.
func sum(current *big.Rat, amount string) *big.Rat {
	if current == nil {
		return rat(amount)
	}

	return new(big.Rat).Add(current, rat(amount))
}

func indexOf(text string, char byte) int {
	for i := 0; i < len(text); i++ {
		if text[i] == char {
			return i
		}
	}

	return -1
}
