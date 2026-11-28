package app

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

const (
	sheetEntries      = "ASIENTOS"
	sheetAccounts     = "CUENTAS"
	sheetInstructions = "INSTRUCCIONES"
	maxImportRows     = 2000
)

var entryHeadings = []string{"CÓDIGO", "FECHA", "CONCEPTO", "REFERENCIA", "BOLÍVARES", "DÓLARES", "PESOS"}

// postableCodes son las cuentas que se pueden asentar: las del plan de v4 menos la apertura.
func postableCodes() []string {
	var codes []string

	for _, code := range legacy.V4SectorCodes() {
		if code != "I-100" {
			codes = append(codes, code)
		}
	}

	return codes
}

// AccountingTemplate arma la plantilla para importar asientos de contabilidad: una fila por asiento, con la cuenta
// (lista desplegable del plan de v4), la fecha, el concepto, el número de referencia y el monto en cada moneda.
func AccountingTemplate() ([]byte, error) {
	file := excelize.NewFile()

	defer func() { _ = file.Close() }()

	if err := file.SetSheetName("Sheet1", sheetEntries); err != nil {
		return nil, err
	}

	for _, name := range []string{sheetInstructions, sheetAccounts} {
		if _, err := file.NewSheet(name); err != nil {
			return nil, err
		}
	}

	head, _ := file.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF", Size: 10},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"261A66"}},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	money, _ := file.NewStyle(&excelize.Style{NumFmt: 4, Font: &excelize.Font{Size: 10}})
	date, _ := file.NewStyle(&excelize.Style{NumFmt: 14, Font: &excelize.Font{Size: 10}})

	for i, heading := range entryHeadings {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = file.SetCellValue(sheetEntries, cell, heading)
	}

	_ = file.SetCellStyle(sheetEntries, "A1", "G1", head)
	_ = file.SetCellStyle(sheetEntries, "B2", "B501", date)
	_ = file.SetCellStyle(sheetEntries, "E2", "G501", money)
	_ = file.SetColWidth(sheetEntries, "A", "A", 12)
	_ = file.SetColWidth(sheetEntries, "B", "B", 13)
	_ = file.SetColWidth(sheetEntries, "C", "C", 44)
	_ = file.SetColWidth(sheetEntries, "D", "D", 18)
	_ = file.SetColWidth(sheetEntries, "E", "G", 15)
	_ = file.SetPanes(sheetEntries, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})

	codes := postableCodes()
	for i, code := range codes {
		a, _ := excelize.CoordinatesToCellName(1, i+1)
		b, _ := excelize.CoordinatesToCellName(2, i+1)
		_ = file.SetCellValue(sheetAccounts, a, code)
		_ = file.SetCellValue(sheetAccounts, b, AccountName(code))
	}

	_ = file.SetColWidth(sheetAccounts, "A", "A", 10)
	_ = file.SetColWidth(sheetAccounts, "B", "B", 36)

	list := excelize.NewDataValidation(true)
	list.Sqref = "A2:A501"
	list.SetSqrefDropList(fmt.Sprintf("%s!$A$1:$A$%d", sheetAccounts, len(codes)))
	_ = file.AddDataValidation(sheetEntries, list)

	title, _ := file.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 12, Color: "261A66"}})
	wrap, _ := file.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})
	_ = file.SetColWidth(sheetInstructions, "A", "A", 120)

	lines := []string{
		"CÓMO LLENAR LA PLANTILLA DE CONTABILIDAD",
		"Una fila por asiento. El mes se elige en la pantalla al importar; todas las fechas deben ser de ese mes.",
		"CÓDIGO: elíjalo de la lista (cuentas del plan de v4: ingresos I-101 a I-112 y egresos E-121 a E-142). La apertura (I-100) no se asienta: sale del mes anterior.",
		"FECHA (opcional): una fecha real, por ejemplo 15/12/2026 o 2026-12-15.",
		"CONCEPTO y REFERENCIA (opcionales): qué fue el movimiento y el número del comprobante o de la transferencia.",
		"BOLÍVARES, DÓLARES y PESOS: escriba el monto en cada moneda en que se movió, con dos decimales como máximo y sin signo. Un asiento necesita al menos un monto.",
		"Los ingresos que salen de los reportes (diezmos, Única, etc.) no se escriben aquí: se calculan solos. Aquí van los egresos y los ingresos que usted asienta a mano.",
		"Si una fila tiene un error, no se importa ninguna: el programa le dice cuáles filas corregir.",
		"Las filas en blanco se ignoran. Los asientos importados se pueden anular uno por uno desde la pantalla Asientos.",
	}

	for i, text := range lines {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = file.SetCellValue(sheetInstructions, cell, text)
	}

	_ = file.SetCellStyle(sheetInstructions, "A1", "A1", title)
	_ = file.SetCellStyle(sheetInstructions, "A2", fmt.Sprintf("A%d", len(lines)), wrap)

	buffer := new(bytes.Buffer)
	if err := file.Write(buffer); err != nil {
		return nil, err
	}

	return buffer.Bytes(), nil
}

type rowProblem struct {
	line int
	text string
}

// ImportResult es lo que dejó una importación de asientos.
type ImportResult struct {
	Count    int      // asientos registrados
	Problems []string // «Fila 5: …»; si hay alguno, no se registró nada
}

// ImportPostings lee la plantilla de asientos y registra todos los del mes, o ninguno si alguna fila tiene un error.
func ImportPostings(db *store.Store, month, path string) (ImportResult, error) {
	if !monthFormat.MatchString(month) {
		return ImportResult{}, fmt.Errorf("el mes debe ser AAAA-MM: %q", month)
	}

	file, err := excelize.OpenFile(path)
	if err != nil {
		return ImportResult{}, errors.New("no se pudo abrir el archivo: debe ser un Excel (.xlsx)")
	}

	defer func() { _ = file.Close() }()

	rows, err := file.GetRows(sheetEntries, excelize.Options{RawCellValue: true})
	if err != nil || len(rows) == 0 {
		return ImportResult{}, fmt.Errorf("el archivo no tiene la hoja %s: use la plantilla de contabilidad", sheetEntries)
	}

	if len(rows) > maxImportRows+1 {
		return ImportResult{}, fmt.Errorf("el archivo tiene más de %d filas", maxImportRows)
	}

	if err := checkEntryHeadings(rows[0]); err != nil {
		return ImportResult{}, err
	}

	var (
		postings []store.Posting
		lines    []int
		problems []rowProblem
	)

	for i := 1; i < len(rows); i++ {
		row := rows[i]
		line := i + 1

		if blankRow(row) {
			continue
		}

		posting, err := readPosting(file, month, row, line)
		if err != nil {
			problems = append(problems, rowProblem{line, err.Error()})

			continue
		}

		postings = append(postings, posting)
		lines = append(lines, line)
	}

	// Además de lo que no se pudo leer, las reglas del almacén (cuenta, mes, montos): todos los problemas a la vez,
	// con su fila, antes de guardar nada.
	invalid := db.CheckEntries(postings)
	for i := range postings {
		if err := invalid[i]; err != nil {
			problems = append(problems, rowProblem{lines[i], err.Error()})
		}
	}

	if len(problems) > 0 {
		sort.Slice(problems, func(a, b int) bool { return problems[a].line < problems[b].line })

		texts := make([]string, len(problems))
		for i, problem := range problems {
			texts[i] = fmt.Sprintf("Fila %d: %s", problem.line, problem.text)
		}

		return ImportResult{Problems: texts}, nil
	}

	if len(postings) == 0 {
		return ImportResult{}, errors.New("el archivo no trae ningún asiento")
	}

	ids, err := db.PostEntries(postings)
	if err != nil {
		var failed *store.PostingError
		if errors.As(err, &failed) {
			return ImportResult{Problems: []string{fmt.Sprintf("Fila %d: %s", lines[failed.Index], failed.Err.Error())}}, nil
		}

		return ImportResult{}, err
	}

	return ImportResult{Count: len(ids)}, nil
}

func checkEntryHeadings(header []string) error {
	for i, want := range entryHeadings {
		got := ""
		if i < len(header) {
			got = strings.ToUpper(strings.Join(strings.Fields(header[i]), " "))
		}

		if got != want {
			return fmt.Errorf("el archivo no tiene el formato esperado: en la columna %d debía decir %q. Use la plantilla de contabilidad", i+1, want)
		}
	}

	return nil
}

func blankRow(row []string) bool {
	for _, value := range row {
		if strings.TrimSpace(value) != "" {
			return false
		}
	}

	return true
}

func readPosting(file *excelize.File, month string, row []string, line int) (store.Posting, error) {
	cell := func(col int) string {
		if col < len(row) {
			return strings.TrimSpace(row[col])
		}

		return ""
	}

	// Del código se toma lo que va antes del primer espacio: «E-121» o «E-121 · Deducción distrital».
	code := strings.ToUpper(strings.Fields(cell(0) + " ")[0])

	date, err := readDate(cell(1))
	if err != nil {
		return store.Posting{}, err
	}

	var amounts [3]*big.Rat

	for k := range amounts {
		name, _ := excelize.CoordinatesToCellName(5+k, line)

		amount, err := readAmount(file, name, cell(4+k))
		if err != nil {
			return store.Posting{}, fmt.Errorf("%s: %w", entryHeadings[4+k], err)
		}

		amounts[k] = amount
	}

	return store.Posting{
		Month: month, Date: date, Code: code, Concept: cell(2), Reference: cell(3),
		Amount: accounting.NewBalance(amounts[0], amounts[1], amounts[2]),
	}, nil
}

// readDate acepta AAAA-MM-DD, DD/MM/AAAA, DD-MM-AAAA o el número de serie de fecha de Excel.
func readDate(text string) (string, error) {
	if text == "" {
		return "", nil
	}

	if serial, err := strconv.ParseFloat(text, 64); err == nil && serial >= 20000 && serial < 80000 {
		parsed, err := excelize.ExcelDateToTime(serial, false)
		if err != nil {
			return "", fmt.Errorf("fecha inválida: %q", text)
		}

		return parsed.Format("2006-01-02"), nil
	}

	for _, layout := range []string{"2006-01-02", "02/01/2006", "02-01-2006", "2/1/2006", "2-1-2006"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.Format("2006-01-02"), nil
		}
	}

	return "", fmt.Errorf("fecha inválida: %q (use, por ejemplo, 15/12/2026)", text)
}

// readAmount lee un monto: una celda numérica de Excel tal cual, un texto en formato venezolano (1.234,56).
func readAmount(file *excelize.File, cellName, text string) (*big.Rat, error) {
	if text == "" {
		return new(big.Rat), nil
	}

	if kind, _ := file.GetCellType(sheetEntries, cellName); kind == excelize.CellTypeNumber || kind == excelize.CellTypeUnset {
		number, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, fmt.Errorf("monto inválido: %q", text)
		}

		// Excel guarda coma flotante: se redondea a centavos solo cuando la diferencia es ruido numérico.
		cents := math.Round(number * 100)
		if math.Abs(number*100-cents) > 1e-6 {
			return nil, fmt.Errorf("el monto %q tiene más de dos decimales", text)
		}

		return new(big.Rat).SetFrac64(int64(cents), 100), nil
	}

	return ParseVEAmount(text)
}
