// Package export escribe tablas simples a un libro de Excel para verlas o imprimirlas. No es la hoja oficial de
// contabilidad (eso es el paquete contabilidad): son las listas y los cuadros de consulta.
package export

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

const (
	sheetName   = "Hoja1"
	firstHeader = 3 // la fila 1 lleva el título; la 2 queda libre
	maxWidth    = 46
)

// Table es lo que se escribe: un título, los encabezados y las filas. Una celda es texto (string), número (float64) o
// vacía (nil).
type Table struct {
	Title   string
	Headers []string
	Rows    [][]any
}

// Write escribe la tabla en un archivo .xlsx nuevo, con los encabezados fijos, los montos con dos decimales y la hoja
// apaisada y ajustada al ancho de la página para imprimirla.
func Write(path string, table Table) error {
	if len(table.Headers) == 0 {
		return errors.New("la tabla no tiene encabezados")
	}

	file := excelize.NewFile()

	defer func() { _ = file.Close() }()

	if err := file.SetSheetName(file.GetSheetName(0), sheetName); err != nil {
		return err
	}

	titleStyle, err := file.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 13}})
	if err != nil {
		return err
	}

	headerStyle, err := file.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"#E7E6E6"}},
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
		Border:    []excelize.Border{{Type: "bottom", Color: "#7F7F7F", Style: 1}},
	})
	if err != nil {
		return err
	}

	amountStyle, err := file.NewStyle(&excelize.Style{NumFmt: 4}) // #,##0.00
	if err != nil {
		return err
	}

	if err := file.SetCellValue(sheetName, "A1", table.Title); err != nil {
		return err
	}

	if err := file.SetCellStyle(sheetName, "A1", "A1", titleStyle); err != nil {
		return err
	}

	widths := make([]int, len(table.Headers))

	for column, header := range table.Headers {
		cell, err := excelize.CoordinatesToCellName(column+1, firstHeader)
		if err != nil {
			return err
		}

		if err := file.SetCellValue(sheetName, cell, header); err != nil {
			return err
		}

		if err := file.SetCellStyle(sheetName, cell, cell, headerStyle); err != nil {
			return err
		}

		widths[column] = utf8.RuneCountInString(header)
	}

	for i, row := range table.Rows {
		if len(row) != len(table.Headers) {
			return fmt.Errorf("la fila %d tiene %d celdas y la tabla %d columnas", i+1, len(row), len(table.Headers))
		}

		for column, value := range row {
			cell, err := excelize.CoordinatesToCellName(column+1, firstHeader+1+i)
			if err != nil {
				return err
			}

			if value == nil {
				continue
			}

			if err := file.SetCellValue(sheetName, cell, value); err != nil {
				return err
			}

			switch typed := value.(type) {
			case float64:
				if err := file.SetCellStyle(sheetName, cell, cell, amountStyle); err != nil {
					return err
				}

				widths[column] = max(widths[column], 14)
			case string:
				widths[column] = max(widths[column], utf8.RuneCountInString(typed))
			}
		}
	}

	for column, width := range widths {
		name, err := excelize.ColumnNumberToName(column + 1)
		if err != nil {
			return err
		}

		if err := file.SetColWidth(sheetName, name, name, float64(min(width, maxWidth)+2)); err != nil {
			return err
		}
	}

	freeze := excelize.Panes{Freeze: true, YSplit: firstHeader, TopLeftCell: fmt.Sprintf("A%d", firstHeader+1), ActivePane: "bottomLeft"}
	if err := file.SetPanes(sheetName, &freeze); err != nil {
		return err
	}

	landscape, fitWidth, fitHeight := "landscape", 1, 0
	if err := file.SetPageLayout(sheetName, &excelize.PageLayoutOptions{Orientation: &landscape, FitToWidth: &fitWidth, FitToHeight: &fitHeight}); err != nil {
		return err
	}

	if err := file.SetSheetProps(sheetName, &excelize.SheetPropsOptions{FitToPage: boolPtr(true)}); err != nil {
		return err
	}

	return file.SaveAs(path)
}

func boolPtr(value bool) *bool { return &value }
