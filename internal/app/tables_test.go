package app

import (
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/export"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
)

func TestMatrixViewOnlyShowsMonthsWithDeliveriesAndMatchesTheCells(t *testing.T) {
	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{
		File: writeSample(t, "2026-11", 1000), Convention: "nation",
	}); err != nil {
		t.Fatal(err)
	}

	matrix, err := db.OfferingMatrix(engine.Diezmos, 2026)
	if err != nil {
		t.Fatal(err)
	}

	view, err := BuildMatrixView(matrix, "ves")
	if err != nil {
		t.Fatal(err)
	}

	if view.Currency != "ves" || len(view.ShownMonths) != 1 || view.ShownMonths[0] != 10 || view.Abbrevs[0] != "NOV" {
		t.Fatalf("vista inesperada: %+v", view)
	}

	if len(view.Table.Rows) != len(matrix.Rows)+1 {
		t.Fatalf("filas: %d y la tabla %d", len(matrix.Rows), len(view.Table.Rows))
	}

	row := matrix.Rows[0]

	if got := view.Table.Rows[0][2]; got != row.Cedula {
		t.Errorf("cédula: %v y debía ser %q", got, row.Cedula)
	}

	want, _ := engine.MustAmount(engine.Format2(row.Total.VES)).Float64()
	if got := view.Table.Rows[0][3]; got != want {
		t.Errorf("total: %v y debía ser %v", got, want)
	}
}

func TestMatrixViewRejectsUnknownCurrencies(t *testing.T) {
	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{
		File: writeSample(t, "2026-11", 1000), Convention: "nation",
	}); err != nil {
		t.Fatal(err)
	}

	matrix, err := db.OfferingMatrix(engine.Diezmos, 2026)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := BuildMatrixView(matrix, "eur"); err == nil {
		t.Fatal("una moneda desconocida debía rechazarse")
	}
}

func TestUnicaViewWritesTheSameCellsAsTheCLIList(t *testing.T) {
	db := openDB(t)

	path := t.TempDir() + "/unica.xlsx"
	sample.Write(t, path, sample.Options{Month: "2026-11", Rates: "500 Bs por dólar y 5 pesos por bolívar"}, []sample.Row{
		{Church: "A", Code: "M1", ID: "100", Type: "Titular", Pastor: "UNO", Amounts: map[int]any{sample.Cell(4, 0): 1000}},
	})

	if _, err := ImportPlantilla(db, PlantillaOptions{File: path, Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	payout, err := UnicaPayout(db, 2026, nil)
	if err != nil {
		t.Fatal(err)
	}

	view := BuildUnicaView(payout)

	if len(view.Table.Headers) != 10 {
		t.Fatalf("encabezados: %v", view.Table.Headers)
	}

	row := payout.Rows[0]

	want := map[int]any{0: row.Church, 1: row.Pastor, 2: row.Cedula, 9: ""}
	for column, expected := range want {
		if got := view.Table.Rows[0][column]; got != expected {
			t.Errorf("columna %d: %v y debía ser %v", column, got, expected)
		}
	}
}

func TestFundTableWritesMonthRowsAndTotals(t *testing.T) {
	db := openDB(t)

	path := t.TempDir() + "/unica.xlsx"
	sample.Write(t, path, sample.Options{Month: "2026-11", Rates: "500 Bs por dólar y 5 pesos por bolívar"}, []sample.Row{
		{Church: "A", Code: "M1", ID: "100", Type: "Titular", Pastor: "UNO", Amounts: map[int]any{sample.Cell(4, 0): 1000}},
	})

	if _, err := ImportPlantilla(db, PlantillaOptions{File: path, Convention: "nation"}); err != nil {
		t.Fatal(err)
	}

	if err := SetFundOpening(db, "unica", "2026-11", accounting.NewBalance(engine.MustAmount("1000"), nil, nil)); err != nil {
		t.Fatal(err)
	}

	months, err := FundStatement(db, "unica", "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	fund, err := FundNamed("unica")
	if err != nil {
		t.Fatal(err)
	}

	table := FundTable(fund, months)

	if len(table.Rows) != 2 {
		t.Fatalf("filas: %d", len(table.Rows))
	}

	if table.Rows[0][0] != "2026-11" || table.Rows[1][0] != "TOTALES" {
		t.Fatalf("primera columna: %v", table.Rows)
	}

	// La apertura no es movimiento: entró 1000 de la Única, quedan 2000.
	if got := table.Rows[1][7]; got != 2000.0 {
		t.Errorf("queda: %v", got)
	}
}

func TestExcelFilesFromSharedTablesOpenAndRoundTrip(t *testing.T) {
	db := openDB(t)
	if _, err := ImportPlantilla(db, PlantillaOptions{
		File: writeSample(t, "2026-11", 1000), Convention: "nation",
	}); err != nil {
		t.Fatal(err)
	}

	matrix, err := db.OfferingMatrix(engine.Diezmos, 2026)
	if err != nil {
		t.Fatal(err)
	}

	view, err := BuildMatrixView(matrix, "ves")
	if err != nil {
		t.Fatal(err)
	}

	path := t.TempDir() + "/matriz.xlsx"
	if err := export.Write(path, view.Table); err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	if got, _ := file.GetCellValue("Hoja1", "A1"); got != view.Title {
		t.Errorf("título: %q", got)
	}

	if got, _ := file.GetCellValue("Hoja1", "D3"); got != "NOV" {
		t.Errorf("encabezado de mes: %q", got)
	}
}
