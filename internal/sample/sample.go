// Package sample arma plantillas de importación de muestra con el mismo formato que la de v4, para las
// pruebas. No lleva datos reales.
package sample

import (
	"fmt"
	"testing"

	"github.com/xuri/excelize/v2"
)

// Groups son los encabezados de la fila 1 de la plantilla de v4, en orden.
var Groups = []string{"DIEZMOS", "EL PODER DEL UNO", "SEDE NACIONAL", "CONVENCIÓN", "ÚNICA SECTORIAL", "CAMPAMENTO DE RETIROS", "ABISOP", "OFRENDA 1", "OFRENDA 2", "OFRENDA 3"}

// Row es un pastor de la muestra. Amounts va por casilla: la clave es grupo*3 + moneda (0 VES, 1 USD, 2 COP).
type Row struct {
	Church, Code, ID, Type, Pastor  string
	Method, Bank, Reference, PaidOn string
	Amounts                         map[int]any
}

// Options cambia lo que la muestra trae por defecto.
type Options struct {
	Month      string
	Rates      string // el texto de la línea de tasa de las instrucciones; vacío para omitirla
	GroupNames map[int]string
}

// Cell es la clave de Amounts para un grupo (0 a 9) y una moneda (0 VES, 1 USD, 2 COP).
func Cell(group, currency int) int { return group*3 + currency }

// Write escribe la muestra en path.
func Write(t *testing.T, path string, options Options, rows []Row) {
	t.Helper()
	if err := WriteFile(path, options, rows); err != nil {
		t.Fatal(err)
	}
}

// WriteFile escribe una plantilla de muestra sin depender del paquete testing. Sirve para
// herramientas locales como la base demo de auditoría; los datos que genera son inventados.
func WriteFile(path string, options Options, rows []Row) error {

	file := excelize.NewFile()
	must := func(err error) error { return err }

	_, err := file.NewSheet("REPORTES")
	if err = must(err); err != nil {
		return err
	}

	_, err = file.NewSheet("INSTRUCCIONES")
	if err = must(err); err != nil {
		return err
	}

	set := func(sheet string, col, row int, value any) {
		cell, err := excelize.CoordinatesToCellName(col, row)
		if err != nil {
			return
		}
		_ = file.SetCellValue(sheet, cell, value)
	}

	for i, heading := range []string{"N°", "IGLESIA", "CÓDIGO", "CÉDULA", "TIPO", "PASTOR", "FORMA DE PAGO", "BANCO", "REFERENCIA", "FECHA DE PAGO"} {
		set("REPORTES", i+1, 1, heading)
	}

	for g, name := range Groups {
		if custom, ok := options.GroupNames[g]; ok {
			name = custom
		}

		set("REPORTES", 11+3*g, 1, name)

		for c, currency := range []string{"VES", "USD", "COP"} {
			set("REPORTES", 11+3*g+c, 2, currency)
		}
	}

	for i, row := range rows {
		line := 3 + i

		set("REPORTES", 1, line, i+1)

		for col, value := range []string{row.Church, row.Code, row.ID, row.Type, row.Pastor, row.Method, row.Bank, row.Reference, row.PaidOn} {
			if value != "" {
				set("REPORTES", 2+col, line, value)
			}
		}

		for key, value := range row.Amounts {
			set("REPORTES", 11+key, line, value)
		}
	}

	set("REPORTES", 6, 3+len(rows), "TOTAL")

	set("INSTRUCCIONES", 1, 1, "CÓMO LLENAR LA PLANTILLA")

	if options.Month != "" {
		set("INSTRUCCIONES", 1, 2, fmt.Sprintf("Una fila por pastor, para los reportes de %s. Las celdas grises no se cambian.", options.Month))
	}

	if options.Rates != "" {
		set("INSTRUCCIONES", 1, 14, options.Rates)
	}

	return file.SaveAs(path)
}

// WriteAccounting arma una hoja de contabilidad de muestra con el mismo formato que contabilidad-sectorial.xlsx:
// los ingresos en las filas 8 a 20, los egresos en las 24 a 45 y los totales y saldos como fórmulas. Los códigos
// vienen de quien llama (I-100 a I-112 y E-121 a E-142).
func WriteAccounting(t *testing.T, path string, codes []string) {
	t.Helper()

	file := excelize.NewFile()
	if _, err := file.NewSheet("Contabilidad Mensual"); err != nil {
		t.Fatal(err)
	}

	put := func(cell string, value any) {
		if err := file.SetCellValue("Contabilidad Mensual", cell, value); err != nil {
			t.Fatal(err)
		}
	}

	put("A1", "CONTABILIDAD MENSUAL")
	put("A5", "SECTOR:")
	put("C5", "FECHA DE INICIO:")
	put("E5", "FECHA DE CIERRE:")
	put("A7", "CÓDIGO")
	put("A23", "CÓDIGO")

	income, expense := 8, 24

	for _, code := range codes {
		if code[0] == 'I' {
			put(fmt.Sprintf("A%d", income), code)
			income++
		} else {
			put(fmt.Sprintf("A%d", expense), code)
			expense++
		}
	}

	formula := func(cell, text string) {
		if err := file.SetCellFormula("Contabilidad Mensual", cell, text); err != nil {
			t.Fatal(err)
		}
	}

	formula("D21", "SUBTOTAL(109,D8:D20)")
	formula("E21", "SUBTOTAL(109,E8:E20)")
	formula("F21", "SUM(F8:F20)")
	formula("D46", "SUBTOTAL(109,D24:D45)")
	formula("E46", "SUBTOTAL(109,E24:E45)")
	formula("F46", "SUM(F24:F45)")
	formula("D48", "D21-D46")
	formula("E50", "E21-E46")
	formula("F52", "F21-F46")

	if err := file.SaveAs(path); err != nil {
		t.Fatal(err)
	}
}
