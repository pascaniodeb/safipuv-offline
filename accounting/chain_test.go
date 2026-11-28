package accounting

import (
	"math/big"
	"strings"
	"testing"
)

func amount(ves, usd, cop string) Balance {
	r := func(text string) *big.Rat {
		value, _ := new(big.Rat).SetString(text)

		return value
	}

	return Balance{r(ves), r(usd), r(cop)}
}

func row(month, kind, code string, line, declared Balance) Row {
	return Row{Month: month, Kind: kind, Code: code, Amount: line, Declared: declared}
}

func TestChainSumsAndLinksMonths(t *testing.T) {
	january := amount("118", "17.26", "1000")
	february := amount("118", "20", "1500")

	rows := []Row{
		row("2026-01", "INGRESO", "I-100", amount("100", "10", "500"), january),
		row("2026-01", "INGRESO", "I-101", amount("50", "10", "1000"), january),
		row("2026-01", "EGRESO", "E-121", amount("32", "2.74", "500"), january),
		// febrero abre con el cierre de enero
		row("2026-02", "INGRESO", "I-100", january, february),
		row("2026-02", "INGRESO", "I-101", amount("0", "5", "800"), february),
		row("2026-02", "EGRESO", "E-123", amount("0", "2.26", "300"), february),
	}

	months, breaks := Chain(rows)
	if len(breaks) != 0 {
		t.Fatalf("la cadena debía cuadrar: %v", breaks)
	}

	if len(months) != 2 || months[0].Closing.VES.Cmp(big.NewRat(118, 1)) != 0 || months[1].Opening.COP.Cmp(big.NewRat(1000, 1)) != 0 {
		t.Errorf("meses: %+v", months)
	}
}

func TestChainFindsWhatDoesNotAddUp(t *testing.T) {
	january := amount("118", "17.26", "1000")

	rows := []Row{
		row("2026-01", "INGRESO", "I-100", amount("100", "10", "500"), january),
		row("2026-01", "INGRESO", "I-101", amount("50", "10", "1000"), january),
		row("2026-01", "EGRESO", "E-121", amount("32", "2.74", "500"), january),
		// febrero abre con un saldo distinto al declarado de enero, y su propio cierre tampoco cuadra
		row("2026-02", "INGRESO", "I-100", amount("118", "17.26", "900"), amount("118", "17.26", "5000")),
	}

	_, breaks := Chain(rows)

	var opening, closing bool

	for _, b := range breaks {
		if b.Month != "2026-02" || b.Currency != "COP" {
			t.Errorf("solo febrero en pesos debía romperse: %v", b)
		}

		opening = opening || strings.Contains(b.What, "la apertura")
		closing = closing || strings.Contains(b.What, "el cierre calculado")
	}

	if !opening || !closing {
		t.Errorf("faltó la ruptura de la apertura (%v) o la del cierre (%v): %v", opening, closing, breaks)
	}

	if len(breaks) != 2 {
		t.Errorf("solo debían ser dos rupturas (la de enero cuadra): %v", breaks)
	}
}

func TestChainDoesNotLinkMonthsThatAreNotConsecutive(t *testing.T) {
	rows := []Row{
		row("2026-01", "INGRESO", "I-100", amount("1", "0", "0"), amount("1", "0", "0")),
		row("2026-03", "INGRESO", "I-100", amount("9", "0", "0"), amount("9", "0", "0")),
	}

	if _, breaks := Chain(rows); len(breaks) != 0 {
		t.Errorf("un mes sin anterior en las filas no se encadena: %v", breaks)
	}
}

func TestPreviousMonth(t *testing.T) {
	for in, want := range map[string]string{"2026-02": "2026-01", "2026-01": "2025-12", "2026-12": "2026-11"} {
		if got := previous(in); got != want {
			t.Errorf("previous(%s) = %s y debía ser %s", in, got, want)
		}
	}
}
