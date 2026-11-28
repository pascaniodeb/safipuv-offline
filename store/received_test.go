package store

import (
	"testing"
)

// Lo recibido se suma por ofrenda y por moneda original, sin convertir, con el nombre que tuvo la casilla.
func TestReceivedSumaPorOfrendaYPorMonedaSinConvertir(t *testing.T) {
	db := open(t)

	if err := db.ImportBook(sampleBook()); err != nil {
		t.Fatal(err)
	}

	lines, total, err := db.Received("2026-01")
	if err != nil {
		t.Fatal(err)
	}

	if len(lines) != 2 {
		t.Fatalf("debían salir dos ofrendas (diezmos y la temporal), no %d: %+v", len(lines), lines)
	}

	tithes := lines[0]
	if tithes.Label != "DIEZMOS" || tithes.Amount.VES.FloatString(2) != "1000.00" || tithes.Amount.USD.FloatString(2) != "2.00" || tithes.Amount.COP.FloatString(2) != "5000.00" {
		t.Errorf("diezmos: cada moneda debía quedar como se recibió: %+v", tithes)
	}

	if extra := lines[1]; extra.Label != "EVANGELISMO SECTORIAL" || extra.Amount.VES.FloatString(2) != "50.00" || extra.Amount.USD.Sign() != 0 {
		t.Errorf("la temporal debía llevar el nombre que tuvo: %+v", extra)
	}

	if total.VES.FloatString(2) != "1050.00" || total.USD.FloatString(2) != "2.00" || total.COP.FloatString(2) != "5000.00" {
		t.Errorf("el total de cada moneda debía sumarse sin convertir: %s / %s / %s", total.VES.FloatString(2), total.USD.FloatString(2), total.COP.FloatString(2))
	}

	// Un mes sin entregas da listas vacías y totales en cero, sin error.
	empty, zero, err := db.Received("2026-03")
	if err != nil || len(empty) != 0 || zero.VES.Sign() != 0 {
		t.Errorf("un mes sin entregas debía dar cero: %v %v", empty, err)
	}
}
