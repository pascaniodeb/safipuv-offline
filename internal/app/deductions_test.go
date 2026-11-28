package app

import (
	"math/big"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// monthWithTithes importa un mes con diezmos recibidos en las tres monedas: 1000 Bs, 100 USD y 100.000 COP. Con 400 Bs por
// dólar y 10 pesos por bolívar, un dólar son 4.000 pesos.
func monthWithTithes(t *testing.T) *store.Store {
	t.Helper()

	db := openDB(t)

	path := templateWith(t, "2026-05", map[string]float64{"K3": 1000, "L3": 100, "M3": 100000})
	if _, err := ImportPlantilla(db, PlantillaOptions{File: path, USD: "400", COP: "10", Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	return db
}

func pendingOf(t *testing.T, db *store.Store, level engine.Level) (ves, usd, cop string) {
	t.Helper()

	view, err := Deductions(db, "2026-05")
	if err != nil {
		t.Fatal(err)
	}

	destination, _ := view.Destination(level)

	return destination.Pending.VES.FloatString(2), destination.Pending.USD.FloatString(2), destination.Pending.COP.FloatString(2)
}

func rate(text string) *big.Rat { return money(text) }

func TestLaDeudaSeLlevaPorMonedaDeOrigen(t *testing.T) {
	db := monthWithTithes(t)

	view, err := Deductions(db, "2026-05")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []struct {
		level         engine.Level
		code          string
		ves, usd, cop string
	}{
		{engine.LevelDistrict, "E-121", "75.00", "7.50", "7500.00"},
		{engine.LevelRegion, "E-122", "135.00", "13.50", "13500.00"},
		{engine.LevelNation, "E-123", "540.00", "54.00", "54000.00"},
	} {
		destination, ok := view.Destination(want.level)
		if !ok || destination.Code != want.code {
			t.Fatalf("%s: destino inesperado: %+v", want.level, destination)
		}

		check(t, string(want.level)+" debe", destination.Owed, want.ves, want.usd, want.cop)
		check(t, string(want.level)+" pendiente", destination.Pending, want.ves, want.usd, want.cop)
		check(t, string(want.level)+" aplicado", destination.Applied, "0.00", "0.00", "0.00")
	}
}

func TestPagarTodoEnLaMonedaDeOrigenAsientaLasTresMonedas(t *testing.T) {
	db := monthWithTithes(t)
	view, _ := Deductions(db, "2026-05")
	district, _ := view.Destination(engine.LevelDistrict)

	id, err := PayDeduction(db, "2026-05", engine.LevelDistrict, "2026-05-20", "COMP-1", PayAllRequests(district, ""))
	if err != nil || id == 0 {
		t.Fatalf("pagar: %d %v", id, err)
	}

	postings, _ := db.Postings("2026-05")
	if len(postings) != 1 || postings[0].Code != "E-121" || postings[0].Date != "2026-05-20" || postings[0].Reference != "COMP-1" {
		t.Fatalf("debía quedar un asiento E-121: %+v", postings)
	}

	check(t, "asiento", postings[0].Amount, "75.00", "7.50", "7500.00")

	ves, usd, cop := pendingOf(t, db, engine.LevelDistrict)
	if ves != "0.00" || usd != "0.00" || cop != "0.00" {
		t.Errorf("tras pagarlo todo no debía quedar nada: %s / %s / %s", ves, usd, cop)
	}

	// Ya saldado: no hay renglones posibles.
	if _, err := PayDeduction(db, "2026-05", engine.LevelDistrict, "", "", []PaymentRequest{{AppliedCurrency: "ves", Applied: rate("1"), PaidCurrency: "ves"}}); err == nil {
		t.Error("un destino saldado no admite más pagos")
	}
}

func TestPagarPorPorcionesYEnVariasDivisas(t *testing.T) {
	db := monthWithTithes(t)

	// Región debe 135 Bs, 13,50 USD y 13.500 COP. Se aplica una parte de los pesos pagándola en dólares
	// (6.000 COP = 600 Bs = 1,50 USD) y una parte de los bolívares pagándola en pesos (100 Bs = 1.000 COP).
	id, err := PayDeduction(db, "2026-05", engine.LevelRegion, "", "", []PaymentRequest{
		{AppliedCurrency: "cop", Applied: rate("6000"), PaidCurrency: "usd"},
		{AppliedCurrency: "ves", Applied: rate("100"), PaidCurrency: "cop"},
	})
	if err != nil {
		t.Fatal(err)
	}

	postings, _ := db.Postings("2026-05")
	if len(postings) != 1 || postings[0].ID != id || postings[0].Code != "E-122" {
		t.Fatalf("un solo asiento E-122: %+v", postings)
	}

	// El asiento lleva solo las monedas que se pagaron.
	check(t, "asiento", postings[0].Amount, "0.00", "1.50", "1000.00")

	// La deuda sigue en sus monedas de origen: lo aplicado.
	ves, usd, cop := pendingOf(t, db, engine.LevelRegion)
	if ves != "35.00" || usd != "13.50" || cop != "7500.00" {
		t.Errorf("pendiente tras el primer pago: %s / %s / %s", ves, usd, cop)
	}

	// Segundo pago: lo que queda, todo en pesos. 35 Bs = 350 COP; 13,50 USD = 5.400 Bs = 54.000 COP; más 7.500 COP.
	view, _ := Deductions(db, "2026-05")
	region, _ := view.Destination(engine.LevelRegion)

	if _, err := PayDeduction(db, "2026-05", engine.LevelRegion, "", "", PayAllRequests(region, "cop")); err != nil {
		t.Fatal(err)
	}

	postings, _ = db.Postings("2026-05")
	if len(postings) != 2 {
		t.Fatalf("dos asientos: %d", len(postings))
	}

	check(t, "segundo asiento", postings[1].Amount, "0.00", "0.00", "61850.00")

	if ves, usd, cop := pendingOf(t, db, engine.LevelRegion); ves != "0.00" || usd != "0.00" || cop != "0.00" {
		t.Errorf("región debía quedar saldada: %s / %s / %s", ves, usd, cop)
	}
}

func TestNoSePuedePagarDeMasNiCompensarEntreMonedas(t *testing.T) {
	db := monthWithTithes(t)

	for name, request := range map[string]PaymentRequest{
		"más de lo debido":           {AppliedCurrency: "ves", Applied: rate("135.01"), PaidCurrency: "ves"},
		"más con otra moneda":        {AppliedCurrency: "usd", Applied: rate("13.51"), PaidCurrency: "cop"},
		"cero":                       {AppliedCurrency: "ves", Applied: rate("0"), PaidCurrency: "ves"},
		"tres decimales":             {AppliedCurrency: "ves", Applied: rate("1.005"), PaidCurrency: "ves"},
		"moneda desconocida":         {AppliedCurrency: "eur", Applied: rate("1"), PaidCurrency: "ves"},
		"fracción que queda en cero": {AppliedCurrency: "cop", Applied: rate("0.01"), PaidCurrency: "usd"},
	} {
		if _, err := PayDeduction(db, "2026-05", engine.LevelRegion, "", "", []PaymentRequest{request}); err == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}

	// Dos renglones que juntos pasan de lo pendiente en una moneda de origen.
	if _, err := PayDeduction(db, "2026-05", engine.LevelRegion, "", "", []PaymentRequest{
		{AppliedCurrency: "ves", Applied: rate("100"), PaidCurrency: "ves"},
		{AppliedCurrency: "ves", Applied: rate("40"), PaidCurrency: "usd"},
	}); err == nil || !strings.Contains(err.Error(), "supera lo pendiente") {
		t.Errorf("dos renglones que suman más de lo debido: %v", err)
	}

	if postings, _ := db.Postings("2026-05"); len(postings) != 0 {
		t.Errorf("ningún rechazo debía dejar asientos: %d", len(postings))
	}

	// Pagar de más sumando varios pagos.
	if _, err := PayDeduction(db, "2026-05", engine.LevelRegion, "", "", []PaymentRequest{{AppliedCurrency: "ves", Applied: rate("100"), PaidCurrency: "ves"}}); err != nil {
		t.Fatal(err)
	}

	if _, err := PayDeduction(db, "2026-05", engine.LevelRegion, "", "", []PaymentRequest{{AppliedCurrency: "ves", Applied: rate("40"), PaidCurrency: "ves"}}); err == nil {
		t.Error("el segundo pago pasa de lo pendiente (quedan 35) y debía rechazarse")
	}
}

func TestAnularElAsientoDevuelveLaDeudaAPendiente(t *testing.T) {
	db := monthWithTithes(t)

	id, err := PayDeduction(db, "2026-05", engine.LevelNation, "", "", []PaymentRequest{{AppliedCurrency: "usd", Applied: rate("20"), PaidCurrency: "usd"}})
	if err != nil {
		t.Fatal(err)
	}

	if _, usd, _ := pendingOf(t, db, engine.LevelNation); usd != "34.00" {
		t.Fatalf("tras pagar 20 de 54 dólares quedan 34: %s", usd)
	}

	if err := Unpost(db, id); err != nil {
		t.Fatal(err)
	}

	if _, usd, _ := pendingOf(t, db, engine.LevelNation); usd != "54.00" {
		t.Errorf("anulado el asiento, la deuda debía volver a 54: %s", usd)
	}

	if rows, _ := db.DeductionPayments("2026-05"); len(rows) != 0 {
		t.Errorf("los renglones del pago debían irse con el asiento: %d", len(rows))
	}
}

// La deducción especial redirige parte de los diezmos de cada nivel a la nación, moneda por moneda.
func TestLaDeduccionEspecialMueveLaDeudaDeCadaMoneda(t *testing.T) {
	db := monthWithTithes(t)

	if _, err := DeclareEmergency(db, engine.Emergency{
		From: "2026-05", To: "2026-05", Percent: rate("50"), Levels: []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion},
	}, "Deducción especial de prueba"); err != nil {
		t.Fatal(err)
	}

	view, err := Deductions(db, "2026-05")
	if err != nil {
		t.Fatal(err)
	}

	district, _ := view.Destination(engine.LevelDistrict)
	region, _ := view.Destination(engine.LevelRegion)
	nation, _ := view.Destination(engine.LevelNation)

	// Distrito 75 → 37,50; región 135 → 67,50; la nación suma 540 + 125 (sector) + 37,50 + 67,50.
	check(t, "distrito", district.Owed, "37.50", "3.75", "3750.00")
	check(t, "región", region.Owed, "67.50", "6.75", "6750.00")
	check(t, "nación", nation.Owed, "770.00", "77.00", "77000.00")

	if !district.Special || !region.Special || !nation.Special {
		t.Error("los tres destinos deben marcar que llevan la deducción especial")
	}

	// Lo debido a todos los destinos más lo que se queda el sector suma exactamente lo recibido.
	totalVES := new(big.Rat).Add(new(big.Rat).Add(district.Owed.VES, region.Owed.VES), nation.Owed.VES)
	if totalVES.FloatString(2) != "875.00" { // 1000 recibido − 125 que se queda el sector con la deducción especial
		t.Errorf("distrito + región + nación = %s", totalVES.FloatString(2))
	}
}
