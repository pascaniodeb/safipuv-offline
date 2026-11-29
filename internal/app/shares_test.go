package app

import (
	"math/big"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func money(text string) *big.Rat {
	value, ok := new(big.Rat).SetString(text)
	if !ok {
		panic("monto inválido: " + text)
	}

	return value
}

func received(key engine.Key, label, ves, usd, cop string) store.ReceivedLine {
	return store.ReceivedLine{Key: key, Label: label, Amount: accounting.NewBalance(money(ves), money(usd), money(cop))}
}

func find(t *testing.T, shares []LevelShare, level engine.Level) LevelShare {
	t.Helper()

	for _, share := range shares {
		if share.Level == level {
			return share
		}
	}

	t.Fatalf("falta el nivel %s", level)

	return LevelShare{}
}

func lineOf(t *testing.T, share LevelShare, label string) ShareLine {
	t.Helper()

	for _, line := range share.Lines {
		if line.Label == label {
			return line
		}
	}

	t.Fatalf("el nivel %s no tiene la línea %q: %+v", share.Level, label, share.Lines)

	return ShareLine{}
}

func check(t *testing.T, what string, got accounting.Balance, ves, usd, cop string) {
	t.Helper()

	if got.VES.FloatString(2) != ves || got.USD.FloatString(2) != usd || got.COP.FloatString(2) != cop {
		t.Errorf("%s: esperaba %s / %s / %s y salió %s / %s / %s", what, ves, usd, cop,
			got.VES.FloatString(2), got.USD.FloatString(2), got.COP.FloatString(2))
	}
}

// El reparto se hace moneda por moneda, con los mismos porcentajes del motor, y cada nivel suma sus líneas.
func TestElRepartoSeHaceMonedaPorMoneda(t *testing.T) {
	lines := []store.ReceivedLine{
		received(engine.Diezmos, "DIEZMOS", "1000", "100", "100000"),
		received(engine.PoderDelUno, "EL PODER DEL UNO", "0", "10", "50000"),
		received(engine.UnicaSectorial, "ÚNICA SECTORIAL", "0", "0", "30000"),
		received(engine.SedeNacional, "SEDE NACIONAL", "0", "20", "0"),
	}

	shares, err := Shares(lines, engine.Rules{ConventionLevel: engine.LevelNation})
	if err != nil {
		t.Fatal(err)
	}

	sector, district, region, nation := find(t, shares, engine.LevelSector), find(t, shares, engine.LevelDistrict), find(t, shares, engine.LevelRegion), find(t, shares, engine.LevelNation)

	// Diezmos: 25 % al sector; 10 % de lo que queda al distrito; 20 % de lo que queda a la región; el resto a la nación.
	check(t, "sector, diezmos", lineOf(t, sector, "DIEZMOS").Amount, "250.00", "25.00", "25000.00")
	check(t, "distrito, diezmos", lineOf(t, district, "DIEZMOS").Amount, "75.00", "7.50", "7500.00")
	check(t, "región, diezmos", lineOf(t, region, "DIEZMOS").Amount, "135.00", "13.50", "13500.00")
	check(t, "nacional, diezmos", lineOf(t, nation, "DIEZMOS").Amount, "540.00", "54.00", "54000.00")

	// Poder del Uno: el Núcleo de Estudio es parte de la región y la nación recibe el resto, sin contarlo dos veces.
	check(t, "sector, poder", lineOf(t, sector, "EL PODER DEL UNO").Amount, "0.00", "1.50", "7500.00")
	check(t, "distrito, poder", lineOf(t, district, "EL PODER DEL UNO").Amount, "0.00", "0.85", "4250.00")
	check(t, "región, poder", lineOf(t, region, "EL PODER DEL UNO").Amount, "0.00", "0.77", "3825.00")
	check(t, "región, núcleo", lineOf(t, region, NucleusLabel).Amount, "0.00", "1.03", "5163.75")
	check(t, "nacional, poder", lineOf(t, nation, "EL PODER DEL UNO").Amount, "0.00", "5.85", "29261.25")

	// Única completa al sector; la Sede Nacional completa a la nación.
	check(t, "sector, única", lineOf(t, sector, "ÚNICA SECTORIAL").Amount, "0.00", "0.00", "30000.00")
	check(t, "nacional, sede", lineOf(t, nation, "SEDE NACIONAL").Amount, "0.00", "20.00", "0.00")

	// Total de deducciones de cada nivel.
	check(t, "total sector", sector.Total, "250.00", "26.50", "62500.00")
	check(t, "total distrito", district.Total, "75.00", "8.35", "11750.00")
	check(t, "total región", region.Total, "135.00", "15.30", "22488.75")
	check(t, "total nacional", nation.Total, "540.00", "79.85", "83261.25")
}

// Lo repartido entre los niveles suma, moneda por moneda y al centavo, exactamente lo recibido, aun con montos que no
// dividen en centavos.
func TestLosNivelesSumanExactamenteLoRecibido(t *testing.T) {
	for _, amounts := range [][3]string{{"333.33", "77.77", "1234567.89"}, {"0.01", "0.03", "0.07"}, {"999999.99", "1.11", "4920226.67"}, {"4086", "212", "4920226.67"}} {
		lines := []store.ReceivedLine{
			received(engine.Diezmos, "DIEZMOS", amounts[0], amounts[1], amounts[2]),
			received(engine.PoderDelUno, "EL PODER DEL UNO", amounts[2], amounts[0], amounts[1]),
		}

		shares, err := Shares(lines, engine.Rules{ConventionLevel: engine.LevelNation})
		if err != nil {
			t.Fatal(err)
		}

		sum := accounting.Zero()
		for _, share := range shares {
			sum = sum.Plus(share.Total)
		}

		want := accounting.Zero()
		for _, line := range lines {
			want = want.Plus(line.Amount)
		}

		if sum.VES.Cmp(want.VES) != 0 || sum.USD.Cmp(want.USD) != 0 || sum.COP.Cmp(want.COP) != 0 {
			t.Errorf("%v: los niveles suman %s / %s / %s y se recibió %s / %s / %s", amounts,
				sum.VES.FloatString(2), sum.USD.FloatString(2), sum.COP.FloatString(2), want.VES.FloatString(2), want.USD.FloatString(2), want.COP.FloatString(2))
		}
	}
}

// Las ofrendas temporales y la convención van al nivel elegido, completas, en su propia moneda.
func TestLasTemporalesYLaConvencionVanAlNivelElegido(t *testing.T) {
	rules := engine.Rules{
		ConventionLevel: engine.LevelRegion,
		Temporaries: map[engine.Key]engine.Temporary{
			engine.Temporal1: {Name: "OFRENDA REGIONAL", Level: engine.LevelRegion},
			engine.Temporal2: {Name: "PLANTA ELÉCTRICA", Level: engine.LevelNation},
		},
	}

	shares, err := Shares([]store.ReceivedLine{
		received(engine.Convencion, "CONVENCIÓN", "500", "0", "0"),
		received(engine.Temporal1, "OFRENDA REGIONAL", "0", "0", "30000"),
		received(engine.Temporal2, "PLANTA ELÉCTRICA", "0", "80", "822381.81"),
	}, rules)
	if err != nil {
		t.Fatal(err)
	}

	region, nation := find(t, shares, engine.LevelRegion), find(t, shares, engine.LevelNation)

	check(t, "región, convención", lineOf(t, region, "CONVENCIÓN").Amount, "500.00", "0.00", "0.00")
	check(t, "región, ofrenda regional", lineOf(t, region, "OFRENDA REGIONAL").Amount, "0.00", "0.00", "30000.00")
	check(t, "nacional, planta", lineOf(t, nation, "PLANTA ELÉCTRICA").Amount, "0.00", "80.00", "822381.81")

	// Una casilla temporal sin nivel no se reparte en silencio: es un error.
	if _, err := Shares([]store.ReceivedLine{received(engine.Temporal3, "SIN NIVEL", "0", "0", "100")}, rules); err == nil {
		t.Error("una temporal sin nivel debía ser un error")
	}
}

// Una planilla puede traer centésimas de más (pesos que eran dólares convertidos): el reparto sigue en centavos exactos,
// porque de lo contrario la deuda con Nacional no se podría pagar (un monto con tres decimales no se aplica).
func TestElRepartoSigueEnCentavosAunqueLaPlantillaTraigaMasDecimales(t *testing.T) {
	rules := engine.Rules{ConventionLevel: engine.LevelNation}

	shares, err := Shares([]store.ReceivedLine{
		received(engine.Diezmos, "DIEZMOS", "0", "0", "4920226.6654"),
		received(engine.PoderDelUno, "EL PODER DEL UNO", "0", "5.004", "215690.5156"),
	}, rules)
	if err != nil {
		t.Fatal(err)
	}

	hundred := big.NewInt(100)

	for _, share := range shares {
		for _, amount := range []*big.Rat{share.Total.VES, share.Total.USD, share.Total.COP} {
			scaled := new(big.Rat).Mul(amount, new(big.Rat).SetInt(hundred))
			if !scaled.IsInt() {
				t.Errorf("%s debía quedar en centavos exactos: %s", share.Label, amount.String())
			}
		}
	}

	// Las partes suman exactamente el total redondeado de lo recibido.
	sum := new(big.Rat)
	for _, share := range shares {
		sum.Add(sum, share.Total.COP)
	}

	if want := new(big.Rat).Add(roundCents(money("4920226.6654")), roundCents(money("215690.5156"))); sum.Cmp(want) != 0 {
		t.Errorf("las partes debían sumar %s y suman %s", want.FloatString(2), sum.FloatString(2))
	}
}
