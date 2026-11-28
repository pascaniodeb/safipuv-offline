// Package contabilidad lee y escribe la hoja oficial de contabilidad del sector (contabilidad-sectorial.xlsx):
// un mes con sus ingresos (I-100 a I-112) y egresos (E-121 a E-142), cada uno con su referencia y sus montos en
// bolívares, dólares y pesos. Escribe sobre una copia de la hoja oficial: respeta su formato y sus fórmulas de
// totales y saldos.
package contabilidad

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

const (
	sheetName = "Contabilidad Mensual"

	sectorCell = "B5"
	fromCell   = "D5"
	toCell     = "F5"

	firstIncomeRow  = 8
	lastIncomeRow   = 20
	firstExpenseRow = 24
	lastExpenseRow  = 45
)

var codeShape = regexp.MustCompile(`^[IE]-\d{3}$`)

// Line es una cuenta de la hoja con lo asentado en el mes.
type Line struct {
	Code      string
	Reference string
	VES       *big.Rat
	USD       *big.Rat
	COP       *big.Rat
}

// Statement es una hoja de contabilidad de un mes.
type Statement struct {
	Sector string
	From   time.Time
	To     time.Time
	Lines  []Line
}

func positions(file *excelize.File) (map[string]int, error) {
	rows, err := file.GetRows(sheetName, excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, fmt.Errorf("la hoja no tiene la pestaña %q: %w", sheetName, err)
	}

	found := map[string]int{}

	for i, row := range rows {
		line := i + 1
		inIncome := line >= firstIncomeRow && line <= lastIncomeRow
		inExpense := line >= firstExpenseRow && line <= lastExpenseRow

		if len(row) == 0 || !codeShape.MatchString(strings.TrimSpace(row[0])) || (!inIncome && !inExpense) {
			continue
		}

		code := strings.TrimSpace(row[0])
		if (strings.HasPrefix(code, "I-") && !inIncome) || (strings.HasPrefix(code, "E-") && !inExpense) {
			return nil, fmt.Errorf("la hoja no tiene el formato esperado: %s está en la fila %d", code, line)
		}

		found[code] = line
	}

	if len(found) == 0 {
		return nil, errors.New("la hoja no tiene ninguna cuenta: no es la contabilidad sectorial")
	}

	return found, nil
}

func number(value *big.Rat) any {
	if value == nil || value.Sign() == 0 {
		return nil
	}

	float, _ := value.Float64()

	return float
}

// Write escribe el mes en una copia de la hoja oficial. Lo que la copia tuviera de otro mes se borra. Los totales y
// los saldos son fórmulas de la hoja: Excel los calcula al abrirla.
func Write(templatePath, outPath string, statement Statement) error {
	file, err := excelize.OpenFile(templatePath)
	if err != nil {
		return fmt.Errorf("no se pudo abrir la hoja oficial: %w", err)
	}

	defer func() { _ = file.Close() }()

	rows, err := positions(file)
	if err != nil {
		return err
	}

	seen := map[string]bool{}

	for _, line := range statement.Lines {
		if _, ok := rows[line.Code]; !ok {
			return fmt.Errorf("la cuenta %s no existe en la hoja oficial", line.Code)
		}

		if seen[line.Code] {
			return fmt.Errorf("la cuenta %s está repetida: súmela antes de escribir", line.Code)
		}

		seen[line.Code] = true
	}

	set := func(cell string, value any) error { return file.SetCellValue(sheetName, cell, value) }

	for _, row := range rows {
		for _, column := range []string{"C", "D", "E", "F"} {
			if err := set(fmt.Sprintf("%s%d", column, row), nil); err != nil {
				return err
			}
		}
	}

	for _, line := range statement.Lines {
		row := rows[line.Code]
		for column, value := range map[string]any{"C": nilIfEmpty(line.Reference), "D": number(line.VES), "E": number(line.USD), "F": number(line.COP)} {
			if err := set(fmt.Sprintf("%s%d", column, row), value); err != nil {
				return err
			}
		}
	}

	for cell, value := range map[string]any{sectorCell: nilIfEmpty(statement.Sector), fromCell: nilIfZero(statement.From), toCell: nilIfZero(statement.To)} {
		// Escribir una fecha le pone a la celda un formato propio: se vuelve a poner el de la hoja oficial.
		style, err := file.GetCellStyle(sheetName, cell)
		if err != nil {
			return err
		}

		if err := set(cell, value); err != nil {
			return err
		}

		if err := file.SetCellStyle(sheetName, cell, cell, style); err != nil {
			return err
		}
	}

	recalculate := true
	if err := file.SetCalcProps(&excelize.CalcPropsOptions{FullCalcOnLoad: &recalculate}); err != nil {
		return err
	}

	return file.SaveAs(outPath)
}

func nilIfZero(day time.Time) any {
	if day.IsZero() {
		return nil
	}

	return day
}

func nilIfEmpty(text string) any {
	if strings.TrimSpace(text) == "" {
		return nil
	}

	return text
}

// Read lee una hoja de contabilidad. Una cuenta con un monto que no es número es un error, no se ignora.
func Read(path string) (*Statement, error) {
	file, err := excelize.OpenFile(path)
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir la hoja: %w", err)
	}

	defer func() { _ = file.Close() }()

	rows, err := positions(file)
	if err != nil {
		return nil, err
	}

	statement := &Statement{}
	raw := excelize.Options{RawCellValue: true}

	if sector, err := file.GetCellValue(sheetName, sectorCell, raw); err == nil {
		statement.Sector = strings.TrimSpace(sector)
	}

	for cell, target := range map[string]*time.Time{fromCell: &statement.From, toCell: &statement.To} {
		text, err := file.GetCellValue(sheetName, cell, raw)
		if err != nil || strings.TrimSpace(text) == "" {
			continue
		}

		serial, ok := new(big.Float).SetString(strings.TrimSpace(text))
		if !ok {
			return nil, fmt.Errorf("la fecha de %s no es una fecha: %q", cell, text)
		}

		value, _ := serial.Float64()

		converted, err := excelize.ExcelDateToTime(value, false)
		if err != nil {
			return nil, fmt.Errorf("la fecha de %s no es válida: %w", cell, err)
		}

		*target = converted
	}

	codes := make([]string, 0, len(rows))
	for code := range rows {
		codes = append(codes, code)
	}

	sortByRow(codes, rows)

	for _, code := range codes {
		line := Line{Code: code}
		row := rows[code]

		reference, _ := file.GetCellValue(sheetName, fmt.Sprintf("C%d", row), raw)
		line.Reference = strings.TrimSpace(reference)

		for column, target := range map[string]**big.Rat{"D": &line.VES, "E": &line.USD, "F": &line.COP} {
			text, _ := file.GetCellValue(sheetName, fmt.Sprintf("%s%d", column, row), raw)

			text = strings.TrimSpace(text)
			if text == "" || text == "-" {
				continue
			}

			value, ok := new(big.Rat).SetString(text)
			if !ok {
				return nil, fmt.Errorf("%s%d (%s): el monto %q no es un número", column, row, code, text)
			}

			if value.Sign() != 0 {
				*target = value
			}
		}

		if line.Reference != "" || line.VES != nil || line.USD != nil || line.COP != nil {
			statement.Lines = append(statement.Lines, line)
		}
	}

	return statement, nil
}

func sortByRow(codes []string, rows map[string]int) {
	for i := 1; i < len(codes); i++ {
		for j := i; j > 0 && rows[codes[j]] < rows[codes[j-1]]; j-- {
			codes[j], codes[j-1] = codes[j-1], codes[j]
		}
	}
}
