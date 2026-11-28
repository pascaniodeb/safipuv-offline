package plantilla

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

// TemplateRow es un pastor ya escrito en la plantilla: las celdas grises que identifican a quien reporta.
type TemplateRow struct {
	Church, Code, Cedula, Kind, Pastor string
}

// TemplateOptions arma la plantilla en blanco del mes.
type TemplateOptions struct {
	Month string        // AAAA-MM; sale en las instrucciones, de donde el importador lo lee
	Rates string        // la línea de tasa («Tasa oficial …: 922.5637 Bs por dólar y 3.893531 pesos por bolívar.»); vacía para omitirla
	Rows  []TemplateRow // los pastores del sector; sin ellos, la plantilla sale sin filas para escribirlos
}

var (
	identityHeadings = []string{"N°", "IGLESIA", "CÓDIGO", "CÉDULA", "TIPO", "PASTOR", "FORMA DE PAGO", "BANCO", "REFERENCIA", "FECHA DE PAGO"}
	templateGroups   = append(append([]string{}, expectedGroups...), "OFRENDA 1", "OFRENDA 2", "OFRENDA 3", "OFRENDA 4")
	identityWidths   = []float64{5, 30, 14, 13, 11, 34, 19, 28, 16, 14}
	paymentChoices   = []string{"EFECTIVO", "TRANSFERENCIA", "PAGO MÓVIL"}

	// banks son los bancos del país con su código, como en la plantilla de v4.
	banks = []string{
		"0102 · BANCO DE VENEZUELA", "0104 · VENEZOLANO DE CRÉDITO", "0105 · BANCO MERCANTIL", "0108 · BBVA BANCO PROVINCIAL",
		"0114 · BANCARIBE", "0115 · BANCO EXTERIOR", "0116 · BANCO OCCIDENTAL DE DESCUENTO", "0128 · BANCO CARONÍ", "0134 · BANESCO",
		"0137 · BANCO SOFITASA", "0138 · BANCO PLAZA", "0146 · BANCO DE LA GENTE EMPRENDEDORA", "0149 · BANCO DEL PUEBLO SOBERANO",
		"0151 · BFC BANCO FONDO COMÚN", "0156 · 100% BANCO", "0157 · DEL SUR", "0163 · BANCO DEL TESORO", "0166 · BANCO AGRÍCOLA DE VENEZUELA",
		"0168 · BANCRECER", "0169 · MI BANCO", "0171 · BANCO ACTIVO", "0172 · BANCAMIGA", "0173 · BANCO INTERNACIONAL DE DESARROLLO",
		"0174 · BANPLUS", "0175 · BANCO DIGITAL DE LOS TRABAJADORES", "0176 · BANCO ESPIRITO SANTO", "0177 · BANFANB", "0190 · CITIBANK", "0191 · BNC",
	}
)

// WriteTemplate escribe la plantilla de importación de reportes (la misma de safipuv.org, con una casilla temporal más): tres hojas
// (REPORTES, INSTRUCCIONES y LISTAS), una fila por pastor, tres columnas (VES, USD y COP) bajo cada ofrenda y los
// totales como fórmulas. Lo que escribe es exactamente lo que Read espera.
func WriteTemplate(options TemplateOptions) ([]byte, error) {
	file := excelize.NewFile()

	defer func() { _ = file.Close() }()

	if err := file.SetSheetName("Sheet1", sheetReports); err != nil {
		return nil, err
	}

	for _, name := range []string{sheetInstructions, "LISTAS"} {
		if _, err := file.NewSheet(name); err != nil {
			return nil, err
		}
	}

	cell := func(col, row int) string {
		name, _ := excelize.CoordinatesToCellName(col, row)

		return name
	}
	put := func(sheet string, col, row int, value any) { _ = file.SetCellValue(sheet, cell(col, row), value) }

	head, _ := file.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF", Size: 10},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"261A66"}},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
	})
	locked, _ := file.NewStyle(&excelize.Style{Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"EBECF8"}}, Font: &excelize.Font{Size: 10}})
	money, _ := file.NewStyle(&excelize.Style{NumFmt: 4, Font: &excelize.Font{Size: 10}}) // #,##0.00
	total, _ := file.NewStyle(&excelize.Style{
		NumFmt: 4, Font: &excelize.Font{Bold: true, Size: 10},
		Fill:   excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F4F5FD"}},
		Border: []excelize.Border{{Type: "top", Color: "261A66", Style: 2}},
	})

	for i, heading := range identityHeadings {
		put(sheetReports, i+1, 1, heading)
		_ = file.MergeCell(sheetReports, cell(i+1, 1), cell(i+1, 2))
		_ = file.SetColWidth(sheetReports, cell(i+1, 1)[:1], cell(i+1, 1)[:1], identityWidths[i])
	}

	lastAmount := firstAmount + 3*len(templateGroups) - 1
	totalCol := lastAmount + 1

	for g, name := range templateGroups {
		first := firstAmount + 3*g
		put(sheetReports, first, 1, name)
		_ = file.MergeCell(sheetReports, cell(first, 1), cell(first+2, 1))

		for c, currency := range []string{"VES", "USD", "COP"} {
			put(sheetReports, first+c, 2, currency)
		}
	}

	for c, currency := range []string{"VES", "USD", "COP"} {
		put(sheetReports, totalCol+c, 2, currency)
	}

	put(sheetReports, totalCol, 1, "TOTAL")
	_ = file.MergeCell(sheetReports, cell(totalCol, 1), cell(totalCol+2, 1))
	_ = file.SetCellStyle(sheetReports, cell(1, 1), cell(totalCol+2, 2), head)
	_ = file.SetRowHeight(sheetReports, 1, 30)

	amountsFrom, _ := excelize.ColumnNumberToName(firstAmount)
	amountsTo, _ := excelize.ColumnNumberToName(totalCol + 2)
	_ = file.SetColWidth(sheetReports, amountsFrom, amountsTo, 12)

	last := firstDataRow + max(len(options.Rows), 1) - 1

	for i, row := range options.Rows {
		line := firstDataRow + i

		put(sheetReports, 1, line, i+1)

		for col, value := range []string{row.Church, row.Code, row.Cedula, row.Kind, row.Pastor} {
			if value != "" {
				put(sheetReports, 2+col, line, value)
			}
		}

		// Los totales de la fila: la suma de las columnas de cada moneda.
		for c := 0; c < 3; c++ {
			parts := make([]string, 0, len(templateGroups))
			for g := range templateGroups {
				parts = append(parts, cell(firstAmount+3*g+c, line))
			}

			_ = file.SetCellFormula(sheetReports, cell(totalCol+c, line), strings.Join(parts, "+"))
		}
	}

	_ = file.SetCellStyle(sheetReports, cell(1, firstDataRow), cell(6, last), locked)
	_ = file.SetCellStyle(sheetReports, cell(firstAmount, firstDataRow), cell(totalCol+2, last), money)

	totalLine := last + 1
	put(sheetReports, 6, totalLine, "TOTAL")

	for col := firstAmount; col <= totalCol+2; col++ {
		name, _ := excelize.ColumnNumberToName(col)
		_ = file.SetCellFormula(sheetReports, cell(col, totalLine), fmt.Sprintf("SUM(%s%d:%s%d)", name, firstDataRow, name, last))
	}

	_ = file.SetCellStyle(sheetReports, cell(1, totalLine), cell(totalCol+2, totalLine), total)
	_ = file.SetPanes(sheetReports, &excelize.Panes{Freeze: true, XSplit: 6, YSplit: 2, TopLeftCell: cell(7, 3), ActivePane: "bottomRight"})

	// Listas desplegables: forma de pago y banco.
	payment := excelize.NewDataValidation(true)
	payment.Sqref = fmt.Sprintf("G%d:G%d", firstDataRow, totalLine+200)
	_ = payment.SetDropList(paymentChoices)
	_ = file.AddDataValidation(sheetReports, payment)

	for i, bank := range banks {
		put("LISTAS", 1, i+1, bank)
	}

	bank := excelize.NewDataValidation(true)
	bank.Sqref = fmt.Sprintf("H%d:H%d", firstDataRow, totalLine+200)
	bank.SetSqrefDropList(fmt.Sprintf("LISTAS!$A$1:$A$%d", len(banks)))
	_ = file.AddDataValidation(sheetReports, bank)

	writeInstructions(file, options, put)

	buffer := new(bytes.Buffer)
	if err := file.Write(buffer); err != nil {
		return nil, err
	}

	return buffer.Bytes(), nil
}

func writeInstructions(file *excelize.File, options TemplateOptions, put func(sheet string, col, row int, value any)) {
	title, _ := file.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 12, Color: "261A66"}})
	wrap, _ := file.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})

	_ = file.SetColWidth(sheetInstructions, "A", "A", 120)

	month := "el mes que elija al importar"
	if options.Month != "" {
		month = options.Month
	}

	lines := []string{
		"CÓMO LLENAR LA PLANTILLA",
		fmt.Sprintf("Una fila por pastor, para los reportes de %s. Las celdas grises (N°, IGLESIA, CÓDIGO, CÉDULA, TIPO y PASTOR) no se cambian: así el sistema reconoce al pastor.", month),
		"Escriba los montos del mes bajo cada ofrenda, en la moneda en que se recibieron: VES (bolívares), USD (dólares) o COP (pesos). Las filas sin montos se ignoran.",
		"CONVENCIÓN es una sola columna: al importar se elige si es la convención nacional, regional o distrital.",
		"OFRENDA 1, OFRENDA 2, OFRENDA 3 y OFRENDA 4 son para colectas temporales (por ejemplo, la ofrenda regional o una planta eléctrica): escriba su nombre en el encabezado o descríbala y elija su nivel al importar. Sin montos, se ignoran.",
		"Con montos, indique cómo llegó el dinero en FORMA DE PAGO (EFECTIVO, TRANSFERENCIA o PAGO MÓVIL). Una forma de pago por fila: vale para todos sus montos. Sin indicarla, se usa la que elija al importar.",
		"Transferencia y pago móvil piden además BANCO (elíjalo de la lista), REFERENCIA y FECHA DE PAGO.",
		"Las columnas TOTAL y la fila TOTAL se calculan solas.",
		"Si un pastor no está en la lista, agréguelo en una fila nueva con su cédula, su iglesia y su código de iglesia.",
	}

	for i, text := range lines {
		put(sheetInstructions, 1, i+1, text)
	}

	_ = file.SetCellStyle(sheetInstructions, "A1", "A1", title)
	_ = file.SetCellStyle(sheetInstructions, "A2", fmt.Sprintf("A%d", len(lines)), wrap)

	row := len(lines) + 2
	put(sheetInstructions, 1, row, "TASA DEL MES")
	_ = file.SetCellStyle(sheetInstructions, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), title)

	if options.Rates != "" {
		put(sheetInstructions, 1, row+1, options.Rates+" Se puede cambiar al importar.")
	} else {
		put(sheetInstructions, 1, row+1, "Si la tasa no está aquí, escríbala al importar (bolívares por dólar y pesos por bolívar).")
	}

	row += 3
	put(sheetInstructions, 1, row, "COLUMNAS DE OFRENDA")
	_ = file.SetCellStyle(sheetInstructions, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), title)

	for i, group := range templateGroups {
		put(sheetInstructions, 1, row+1+i, group)
	}

	row += len(templateGroups) + 2
	put(sheetInstructions, 1, row, "BANCOS (código y nombre)")
	_ = file.SetCellStyle(sheetInstructions, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), title)

	for i, bank := range banks {
		put(sheetInstructions, 1, row+1+i, bank)
	}
}
