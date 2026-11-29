package store

import (
	"errors"
	"math/big"
	"strings"
	"testing"
)

func exchangeMonth(t *testing.T) (*Store, *Result) {
	t.Helper()

	db := loaded(t)
	if err := db.SetOpening("2026-11", bal("118", "17.26", "1000")); err != nil {
		t.Fatal(err)
	}

	before, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	return db, before
}

func TestElCambioDeDivisasBajaLaMonedaEntregadaYSubeLaRecibida(t *testing.T) {
	db, before := exchangeMonth(t)

	id, err := db.RecordExchange(Exchange{Month: "2026-11", FromCurrency: "cop", From: rat("1000"), ToCurrency: "usd", To: rat("2.5"), Description: "compré dólares"})
	if err != nil || id == 0 {
		t.Fatalf("el cambio debía registrarse: %d %v", id, err)
	}

	after, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	// La caja baja 1000 COP y sube 2,50 USD; los bolívares no se tocan, y los ingresos y egresos tampoco.
	if got := new(big.Rat).Sub(after.Closing.COP, before.Closing.COP); got.Cmp(rat("-1000")) != 0 {
		t.Errorf("los pesos debían bajar 1000: %s", got.FloatString(2))
	}

	if got := new(big.Rat).Sub(after.Closing.USD, before.Closing.USD); got.Cmp(rat("2.5")) != 0 {
		t.Errorf("los dólares debían subir 2,50: %s", got.FloatString(2))
	}

	if after.Closing.VES.Cmp(before.Closing.VES) != 0 || after.Income.COP.Cmp(before.Income.COP) != 0 || after.Expense.COP.Cmp(before.Expense.COP) != 0 {
		t.Error("el cambio no debía tocar bolívares, ingresos ni egresos")
	}

	if after.Exchange.COP.Cmp(rat("-1000")) != 0 || after.Exchange.USD.Cmp(rat("2.5")) != 0 {
		t.Errorf("el efecto neto del cambio: %+v", after.Exchange)
	}

	// En la hoja oficial va dentro de otros ingresos (I-112), con su signo, y la hoja cuadra con el mismo cierre.
	wasOther := line(before, "I-112")
	other := line(after, "I-112")

	if gotCOP := new(big.Rat).Sub(other.COP, wasOther.COP); gotCOP.Cmp(rat("-1000")) != 0 {
		t.Errorf("I-112 debía bajar 1000 pesos por el cambio: %s", gotCOP.FloatString(2))
	}

	if gotUSD := new(big.Rat).Sub(other.USD, orZeroRat(wasOther.USD)); gotUSD.Cmp(rat("2.5")) != 0 || !strings.Contains(other.Reference, "CAMBIO DE DIVISAS") {
		t.Errorf("I-112 debía subir 2,50 dólares y decir que incluye el cambio: %+v", other)
	}

	list, err := db.Exchanges("2026-11")
	if err != nil || len(list) != 1 || list[0].Description != "COMPRÉ DÓLARES" || list[0].Date != "2026-11-30" {
		t.Errorf("el cambio debía quedar con descripción en mayúsculas y fecha de fin de mes: %+v %v", list, err)
	}
}

func TestElCambioNoAdmiteSobregiroNiDatosInvalidos(t *testing.T) {
	db, before := exchangeMonth(t)

	tooMuch := new(big.Rat).Add(before.Closing.COP, rat("0.01"))
	if _, err := db.RecordExchange(Exchange{Month: "2026-11", FromCurrency: "cop", From: tooMuch, ToCurrency: "usd", To: rat("1")}); !errors.Is(err, ErrNotEnoughFunds) {
		t.Errorf("cambiar más de lo que hay debía fallar con ErrNotEnoughFunds: %v", err)
	}

	cases := map[string]Exchange{
		"misma moneda":      {Month: "2026-11", FromCurrency: "usd", From: rat("1"), ToCurrency: "usd", To: rat("1")},
		"monto cero":        {Month: "2026-11", FromCurrency: "cop", From: rat("0"), ToCurrency: "usd", To: rat("1")},
		"tres decimales":    {Month: "2026-11", FromCurrency: "cop", From: rat("1.234"), ToCurrency: "usd", To: rat("1")},
		"moneda inválida":   {Month: "2026-11", FromCurrency: "eur", From: rat("1"), ToCurrency: "usd", To: rat("1")},
		"fecha de otro mes": {Month: "2026-11", Date: "2026-12-01", FromCurrency: "cop", From: rat("1"), ToCurrency: "usd", To: rat("1")},
	}

	for name, exchange := range cases {
		if _, err := db.RecordExchange(exchange); err == nil {
			t.Errorf("%s debía rechazarse", name)
		}
	}

	if _, err := db.RecordExchange(Exchange{Month: "2027-05", FromCurrency: "cop", From: rat("1"), ToCurrency: "usd", To: rat("1")}); !errors.Is(err, ErrNoMonth) {
		t.Errorf("un mes inexistente debía fallar con ErrNoMonth: %v", err)
	}

	if list, _ := db.Exchanges("2026-11"); len(list) != 0 {
		t.Errorf("nada de eso debía guardarse: %+v", list)
	}
}

func TestAnularUnCambioRestauraElSaldo(t *testing.T) {
	db, before := exchangeMonth(t)

	id, err := db.RecordExchange(Exchange{Month: "2026-11", Date: "2026-11-15", FromCurrency: "ves", From: rat("100"), ToCurrency: "cop", To: rat("900")})
	if err != nil {
		t.Fatal(err)
	}

	if err := db.DeleteExchange(id); err != nil {
		t.Fatal(err)
	}

	after, err := db.Statement("2026-11")
	if err != nil {
		t.Fatal(err)
	}

	if after.Closing.VES.Cmp(before.Closing.VES) != 0 || after.Closing.COP.Cmp(before.Closing.COP) != 0 {
		t.Error("anular el cambio debía devolver el saldo")
	}

	if err := db.DeleteExchange(id); err == nil {
		t.Error("anular un cambio que ya no existe debía fallar")
	}
}

func orZeroRat(value *big.Rat) *big.Rat {
	if value == nil {
		return new(big.Rat)
	}

	return value
}
