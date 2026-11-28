package engine

import (
	"errors"
	"math/big"
	"math/rand"
	"testing"
)

func rat(text string) *big.Rat { return MustAmount(text) }

func equal(t *testing.T, label string, got *big.Rat, want string) {
	t.Helper()

	if got.Cmp(rat(want)) != 0 {
		t.Errorf("%s: se esperaba %s y salió %s", label, want, got.FloatString(6))
	}
}

func TestOrderIsThePermanentSevenThenFourTemporarySlots(t *testing.T) {
	want := []Key{Diezmos, PoderDelUno, SedeNacional, Convencion, UnicaSectorial, CampamentoRetiros, Abisop, Temporal1, Temporal2, Temporal3, Temporal4}

	if len(Order) != len(want) {
		t.Fatalf("hay %d columnas y debían ser %d", len(Order), len(want))
	}

	seen := map[Key]bool{}

	for i, key := range Order {
		if key != want[i] {
			t.Errorf("posición %d: se esperaba %s y está %s", i+1, want[i], key)
		}

		if seen[key] {
			t.Errorf("la columna %s está repetida", key)
		}

		seen[key] = true

		if key.IsTemporary() != (i >= 7) {
			t.Errorf("%s: la marca de temporal no corresponde a su posición", key)
		}
	}

	// Evangelismo Sectorial y la Ofrenda Regional no son categorías: son nombres de una casilla temporal.
	for _, name := range []Key{"evangelismo_sectorial", "ofrenda_regional"} {
		if name.Known() {
			t.Errorf("%s no debe ser una columna permanente", name)
		}
	}
}

func TestToVESConvertsDollarsAndPesos(t *testing.T) {
	rates := Rates{USD: rat("756.71"), COP: rat("4.17")}

	got, err := rates.ToVES(Amounts{VES: rat("100"), USD: rat("2"), COP: rat("417")})
	if err != nil {
		t.Fatal(err)
	}

	// 100 + 2 × 756,71 + 417 ÷ 4,17 = 100 + 1513,42 + 100
	equal(t, "bolívares", got, "1713.42")
}

func TestToVESWithoutRateFailsInsteadOfGuessing(t *testing.T) {
	_, err := Rates{}.ToVES(Amounts{USD: rat("1")})
	if !errors.Is(err, ErrMissingRate) {
		t.Fatalf("sin tasa del dólar debía fallar con ErrMissingRate: %v", err)
	}

	_, err = Rates{USD: rat("100")}.ToVES(Amounts{COP: rat("1")})
	if !errors.Is(err, ErrMissingRate) {
		t.Fatalf("sin tasa de pesos debía fallar con ErrMissingRate: %v", err)
	}

	// Sin dólares ni pesos no hace falta ninguna tasa.
	if _, err := (Rates{}).ToVES(Amounts{VES: rat("5")}); err != nil {
		t.Fatalf("solo bolívares no necesita tasas: %v", err)
	}
}

func TestCascadeByHand(t *testing.T) {
	cases := []struct {
		name string
		key  Key
		want map[string]string // nivel/concepto → monto, sobre 1.000.000
	}{
		{"diezmos", Diezmos, map[string]string{
			"sector/diezmos": "250000", "district/diezmos": "75000", "region/diezmos": "135000", "nation/diezmos": "540000",
		}},
		{"poder del uno", PoderDelUno, map[string]string{
			"sector/poder_uno": "150000", "district/poder_uno": "85000", "region/poder_uno": "76500",
			"region/nucleo_estudio": "103275", "nation/poder_uno": "585225",
		}},
		{"única", UnicaSectorial, map[string]string{"sector/unica_sectorial": "1000000"}},
		{"campamento", CampamentoRetiros, map[string]string{"sector/camp_retiros": "1000000"}},
		{"abisop", Abisop, map[string]string{"sector/abisop": "1000000"}},
		{"sede nacional", SedeNacional, map[string]string{"nation/sede_nacional": "1000000"}},
		{"convención nacional", Convencion, map[string]string{"nation/convencion": "1000000"}},
	}

	rules := Rules{ConventionLevel: LevelNation}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parts, err := Distribute(c.key, rat("1000000"), rules)
			if err != nil {
				t.Fatal(err)
			}

			if len(parts) != len(c.want) {
				t.Fatalf("hay %d partes y debían ser %d", len(parts), len(c.want))
			}

			for _, part := range parts {
				equal(t, string(part.Level)+"/"+part.Concept, part.Amount, c.want[string(part.Level)+"/"+part.Concept])
			}
		})
	}
}

func TestConventionAndTemporariesGoWholeToTheirLevel(t *testing.T) {
	for _, level := range []Level{LevelDistrict, LevelRegion, LevelNation} {
		parts, err := Distribute(Convencion, rat("10"), Rules{ConventionLevel: level})
		if err != nil || len(parts) != 1 || parts[0].Level != level {
			t.Errorf("la convención debía ir completa a %s: %v %v", level, parts, err)
		}
	}

	if _, err := Distribute(Convencion, rat("10"), Rules{ConventionLevel: LevelSector}); err == nil {
		t.Error("la convención no puede quedarse en el sector")
	}

	if _, err := Distribute(Convencion, rat("10"), Rules{}); err == nil {
		t.Error("sin nivel de convención debía fallar")
	}

	rules := Rules{Temporaries: map[Key]Temporary{Temporal1: {Name: "OFRENDA REGIONAL", Level: LevelRegion}}}

	parts, err := Distribute(Temporal1, rat("30000"), rules)
	if err != nil || len(parts) != 1 || parts[0].Level != LevelRegion {
		t.Errorf("la casilla temporal debía ir completa a la región: %v %v", parts, err)
	}

	if _, err := Distribute(Temporal2, rat("1"), rules); err == nil {
		t.Error("una casilla sin nivel asignado debía fallar")
	}
}

// Las partes de cada ofrenda suman exactamente su total, con cualquier monto.
func TestPartsAlwaysSumToTheTotal(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	rules := Rules{
		ConventionLevel: LevelRegion,
		Temporaries:     map[Key]Temporary{Temporal1: {Level: LevelSector}, Temporal2: {Level: LevelNation}, Temporal3: {Level: LevelDistrict}, Temporal4: {Level: LevelRegion}},
	}

	for i := 0; i < 500; i++ {
		total := new(big.Rat).SetFrac64(random.Int63n(90_000_000_000), 97)

		for _, key := range Order {
			parts, err := Distribute(key, total, rules)
			if err != nil {
				t.Fatal(err)
			}

			sum := new(big.Rat)
			for _, part := range parts {
				sum.Add(sum, part.Amount)
			}

			if sum.Cmp(total) != 0 {
				t.Fatalf("%s: las partes suman %s y el total es %s", key, sum.FloatString(8), total.FloatString(8))
			}
		}
	}
}

func buildSmall(t *testing.T) *Report {
	t.Helper()

	cfg := Config{
		Rates: Rates{USD: rat("500"), COP: rat("5")},
		Rules: Rules{
			ConventionLevel: LevelNation,
			Temporaries:     map[Key]Temporary{Temporal1: {Name: "OFRENDA REGIONAL", Level: LevelRegion}},
		},
	}
	rows := []Row{{ID: "V-1", Pastor: "UNO", Church: "A"}, {ID: "V-2", Pastor: "DOS", Church: "B"}}
	entries := []Entry{
		{RowID: "V-1", Offering: Diezmos, Amounts: Amounts{VES: rat("1000")}},
		{RowID: "V-1", Offering: Diezmos, Amounts: Amounts{USD: rat("2")}},
		{RowID: "V-2", Offering: Diezmos, Amounts: Amounts{COP: rat("5000")}},
		{RowID: "V-2", Offering: UnicaSectorial, Amounts: Amounts{VES: rat("300")}},
		{RowID: "V-2", Offering: Temporal1, Amounts: Amounts{VES: rat("50")}},
	}

	report, err := Build(cfg, rows, entries)
	if err != nil {
		t.Fatal(err)
	}

	return report
}

func TestBuildTotalsAndLevels(t *testing.T) {
	report := buildSmall(t)

	// Pastor 1: 1000 + 2 × 500 = 2000. Pastor 2: 5000 ÷ 5 = 1000 de diezmos.
	equal(t, "fila 1", report.Rows[0].Total, "2000")
	equal(t, "fila 2", report.Rows[1].Total, "1350")
	equal(t, "total diezmos", report.Totals[Diezmos], "3000")
	equal(t, "total general", report.Grand, "3350")

	// Diezmos 3000 → sector 750, distrito 225, región 405, nación 1620. Única 300 → sector. Temporal 50 → región.
	equal(t, "sector", report.ByLevel[LevelSector], "1050")
	equal(t, "distrito", report.ByLevel[LevelDistrict], "225")
	equal(t, "región", report.ByLevel[LevelRegion], "455")
	equal(t, "nación", report.ByLevel[LevelNation], "1620")
	equal(t, "temporal en región", report.Amount(LevelRegion, string(Temporal1)), "50")

	sum := new(big.Rat)
	for _, level := range Levels() {
		sum.Add(sum, report.ByLevel[level])
	}

	if sum.Cmp(report.Grand) != 0 {
		t.Errorf("sector + distrito + región + nación suman %s y el total es %s", sum.FloatString(4), report.Grand.FloatString(4))
	}
}

func TestBuildNeverDropsDataSilently(t *testing.T) {
	cfg := Config{Rates: Rates{USD: rat("1"), COP: rat("1")}, Rules: Rules{ConventionLevel: LevelNation}}
	rows := []Row{{ID: "V-1"}}

	cases := map[string][]Entry{
		"pastor que no está en la lista": {{RowID: "V-9", Offering: Diezmos, Amounts: Amounts{VES: rat("1")}}},
		"ofrenda desconocida":            {{RowID: "V-1", Offering: "evangelismo_sectorial", Amounts: Amounts{VES: rat("1")}}},
	}

	for name, entries := range cases {
		if _, err := Build(cfg, rows, entries); err == nil {
			t.Errorf("%s: debía fallar", name)
		}
	}

	if _, err := Build(cfg, []Row{{ID: "V-1"}, {ID: "V-1"}}, nil); err == nil {
		t.Error("un pastor repetido debía fallar")
	}

	if _, err := Build(cfg, []Row{{ID: ""}}, nil); err == nil {
		t.Error("una fila sin ID debía fallar")
	}

	missing := Config{Rules: Rules{ConventionLevel: LevelNation}}

	_, err := Build(missing, rows, []Entry{{RowID: "V-1", Offering: Diezmos, Amounts: Amounts{USD: rat("1")}}})
	if !errors.Is(err, ErrMissingRate) {
		t.Errorf("sin tasa debía fallar con ErrMissingRate: %v", err)
	}
}

func TestTemporaryWithAmountsNeedsALevel(t *testing.T) {
	cfg := Config{Rates: Rates{}, Rules: Rules{ConventionLevel: LevelNation}}

	_, err := Build(cfg, []Row{{ID: "V-1"}}, []Entry{{RowID: "V-1", Offering: Temporal2, Amounts: Amounts{VES: rat("10")}}})
	if err == nil {
		t.Error("una casilla temporal con montos y sin nivel debía fallar")
	}

	// Sin montos no hace falta configurarla.
	if _, err := Build(cfg, []Row{{ID: "V-1"}}, nil); err != nil {
		t.Errorf("sin montos no debía fallar: %v", err)
	}
}

func TestFormat2RoundsHalfAwayFromZero(t *testing.T) {
	for in, want := range map[string]string{"1.005": "1.01", "1.004": "1.00", "0": "0.00", "2.5": "2.50"} {
		if got := Format2(rat(in)); got != want {
			t.Errorf("Format2(%s) = %s y debía ser %s", in, got, want)
		}
	}
}

func TestParseAmount(t *testing.T) {
	for _, zero := range []string{"", "-", "  "} {
		if value, err := ParseAmount(zero); err != nil || value.Sign() != 0 {
			t.Errorf("%q debía ser cero: %v %v", zero, value, err)
		}
	}

	if _, err := ParseAmount("12,5"); err == nil {
		t.Error("la coma decimal no es válida: el monto se escribe con punto")
	}
}

func TestTemporarySlotsAreNotLimitedToThree(t *testing.T) {
	for n := 1; n <= 6; n++ {
		key := Temporal(n)
		if !key.IsTemporary() || key.Slot() != n || !key.Known() {
			t.Errorf("%s debía ser una casilla temporal válida", key)
		}
	}

	for _, bad := range []Key{"temporal_0", "temporal_-1", "temporal_x", "temporal_01", "temporal_", "evangelismo_sectorial"} {
		if bad.Known() {
			t.Errorf("%q no debía ser una clave válida", bad)
		}
	}

	// En mayo y junio de 2026 el historial trae cuatro colectas a la vez: el cálculo debe poder con ellas.
	cfg := Config{
		Rates: Rates{USD: rat("100"), COP: rat("10")},
		Rules: Rules{
			ConventionLevel: LevelNation,
			Temporaries: map[Key]Temporary{
				Temporal1: {Name: "OFRENDA 1", Level: LevelNation}, Temporal2: {Name: "OFRENDA 2", Level: LevelNation},
				Temporal3: {Name: "EVANGELISMO SECTORIAL", Level: LevelSector}, Temporal(4): {Name: "OFRENDA REGIONAL", Level: LevelRegion},
			},
		},
	}
	entries := []Entry{
		{RowID: "V-1", Offering: Temporal3, Amounts: Amounts{COP: rat("300")}},
		{RowID: "V-1", Offering: Temporal(4), Amounts: Amounts{VES: rat("20")}},
	}

	report, err := Build(cfg, []Row{{ID: "V-1"}}, entries)
	if err != nil {
		t.Fatal(err)
	}

	want := []Key{Diezmos, PoderDelUno, SedeNacional, Convencion, UnicaSectorial, CampamentoRetiros, Abisop, Temporal1, Temporal2, Temporal3, Temporal(4)}
	if len(report.Keys) != len(want) {
		t.Fatalf("columnas: %v", report.Keys)
	}

	for i, key := range want {
		if report.Keys[i] != key {
			t.Errorf("columna %d: se esperaba %s y está %s", i+1, key, report.Keys[i])
		}
	}

	equal(t, "evangelismo al sector", report.Amount(LevelSector, string(Temporal3)), "30")
	equal(t, "regional a la región", report.Amount(LevelRegion, string(Temporal(4))), "20")
	equal(t, "total", report.Grand, "50")
}
