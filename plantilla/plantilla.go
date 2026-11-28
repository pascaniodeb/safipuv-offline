// Package plantilla lee la plantilla de importación de reportes de v4 (plantilla-importacion-reportes.xlsx),
// el archivo que el tesorero llena cada mes: una fila por pastor y, por cada ofrenda, bolívares, dólares y
// pesos. Solo lee: nunca modifica el archivo.
package plantilla

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

const (
	sheetReports      = "REPORTES"
	sheetInstructions = "INSTRUCCIONES"

	firstDataRow = 3 // las filas 1 y 2 son los encabezados
	firstAmount  = 11
	identityCols = 10 // N°, iglesia, código, cédula, tipo, pastor y los cuatro datos del pago
)

// expectedGroups son los encabezados de la fila 1, en orden: las siete permanentes y después las tres
// casillas temporales, que el tesorero puede renombrar.
var expectedGroups = []string{"DIEZMOS", "EL PODER DEL UNO", "SEDE NACIONAL", "CONVENCIÓN", "ÚNICA SECTORIAL", "CAMPAMENTO DE RETIROS", "ABISOP"}

var (
	monthPattern = regexp.MustCompile(`(\d{4}-\d{2})`)
	ratesPattern = regexp.MustCompile(`([\d.]+) Bs por dólar y ([\d.]+) pesos por bolívar`)
)

// Issue es algo que el lector encontró en una fila.
type Issue struct {
	Row     int
	Message string
}

// Row es una fila de la plantilla: un pastor y lo que entregó el mes.
type Row struct {
	Line       int // fila del archivo
	Number     int
	Church     string
	ChurchCode string
	ID         string // la cédula
	Type       string // Titular o Adjunto
	Pastor     string
	Method     string
	Bank       string
	Reference  string
	PaidOn     string
	Amounts    map[engine.Key]engine.Amounts
}

// Sheet es lo leído de la plantilla.
type Sheet struct {
	Month  string // AAAA-MM, de la hoja de instrucciones; vacío si no lo trae
	USD    string // tasa oficial que trae la hoja de instrucciones; vacía si no la trae
	COP    string
	Names  map[engine.Key]string // los nombres que el tesorero le puso a las casillas temporales
	Rows   []Row
	Issues []Issue
}

func clean(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// Read lee la plantilla. Lo que no cuadra con el formato esperado es un error; los datos dudosos de una
// fila quedan como Issue y la fila no se descarta en silencio.
func Read(path string) (*Sheet, error) {
	file, err := excelize.OpenFile(path)
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir la plantilla: %w", err)
	}

	defer func() { _ = file.Close() }()

	rows, err := file.GetRows(sheetReports, excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, fmt.Errorf("la plantilla no tiene la hoja %s: %w", sheetReports, err)
	}

	if len(rows) < firstDataRow {
		return nil, fmt.Errorf("la hoja %s no tiene filas", sheetReports)
	}

	sheet := &Sheet{Names: map[engine.Key]string{}}

	if err := checkHeaders(rows[0], rows[1], sheet); err != nil {
		return nil, err
	}

	sheet.readInstructions(file)

	seen := map[string]int{}

	for i := firstDataRow - 1; i < len(rows); i++ {
		row := rows[i]
		cell := func(n int) string {
			if n < len(row) {
				return strings.TrimSpace(row[n])
			}

			return ""
		}

		if cell(3) == "" && (cell(5) == "" || strings.EqualFold(cell(5), "TOTAL")) {
			break // la fila de totales (lleva «TOTAL» donde va el pastor) o el final de la lista
		}

		line := i + 1
		parsed := Row{
			Line: line, Church: clean(cell(1)), ChurchCode: cell(2), ID: cell(3), Type: cell(4), Pastor: clean(cell(5)),
			Method: strings.ToUpper(cell(6)), Bank: cell(7), Reference: cell(8), PaidOn: cell(9),
			Amounts: map[engine.Key]engine.Amounts{},
		}

		if _, err := fmt.Sscan(cell(0), &parsed.Number); err != nil {
			parsed.Number = len(sheet.Rows) + 1
		}

		if parsed.ID == "" {
			sheet.issue(line, "el pastor %q no tiene cédula: no se puede identificar", parsed.Pastor)

			continue
		}

		if first, duplicated := seen[parsed.ID]; duplicated {
			sheet.issue(line, "la cédula %s ya aparece en la fila %d: se omite esta", parsed.ID, first)

			continue
		}

		seen[parsed.ID] = line

		hasAmounts := sheet.readAmounts(&parsed, row)
		sheet.checkPayment(parsed, hasAmounts)
		sheet.Rows = append(sheet.Rows, parsed)
	}

	if len(sheet.Rows) == 0 {
		return nil, fmt.Errorf("la hoja %s no trae ningún pastor", sheetReports)
	}

	return sheet, nil
}

func (s *Sheet) issue(row int, format string, args ...any) {
	s.Issues = append(s.Issues, Issue{Row: row, Message: fmt.Sprintf(format, args...)})
}

func checkHeaders(groups, currencies []string, sheet *Sheet) error {
	for i, want := range expectedGroups {
		col := firstAmount - 1 + 3*i

		if col >= len(groups) || clean(strings.ToUpper(groups[col])) != want {
			got := ""
			if col < len(groups) {
				got = groups[col]
			}

			return fmt.Errorf("la plantilla no tiene el formato esperado: en la columna %d debía decir %q y dice %q", col+1, want, got)
		}
	}

	for i, key := range engine.Order {
		// La cuarta casilla temporal es opcional: una plantilla de tres casillas sigue siendo válida.
		if key == engine.Temporal4 && firstAmount-1+3*i >= len(currencies) && firstAmount-1+3*i >= len(groups) {
			continue
		}

		for offset, want := range []string{"VES", "USD", "COP"} {
			col := firstAmount - 1 + 3*i + offset
			if col >= len(currencies) || strings.ToUpper(strings.TrimSpace(currencies[col])) != want {
				return fmt.Errorf("la plantilla no tiene el formato esperado: la fila 2 debía decir %s en la columna %d", want, col+1)
			}
		}

		if key.IsTemporary() {
			col := firstAmount - 1 + 3*i
			name := clean(groups[min(col, len(groups)-1)])

			if col < len(groups) && name != "" && strings.ToUpper(name) != key.Label() {
				sheet.Names[key] = strings.ToUpper(name)
			}
		}
	}

	return nil
}

// readInstructions toma el mes y la tasa oficial que la plantilla trae escritos en sus instrucciones.
func (s *Sheet) readInstructions(file *excelize.File) {
	lines, err := file.GetRows(sheetInstructions, excelize.Options{RawCellValue: true})
	if err != nil {
		return
	}

	for _, line := range lines {
		if len(line) == 0 {
			continue
		}

		if s.Month == "" && strings.Contains(line[0], "reportes de") {
			if match := monthPattern.FindStringSubmatch(line[0]); match != nil {
				s.Month = match[1]
			}
		}

		if s.USD == "" {
			if match := ratesPattern.FindStringSubmatch(line[0]); match != nil {
				s.USD, s.COP = match[1], match[2]
			}
		}
	}
}

// readAmounts lee las diez ofrendas por tres monedas de una fila y dice si trae algún monto.
func (s *Sheet) readAmounts(parsed *Row, row []string) bool {
	any := false

	for i, key := range engine.Order {
		var amounts engine.Amounts

		for offset, target := range []**big.Rat{&amounts.VES, &amounts.USD, &amounts.COP} {
			col := firstAmount - 1 + 3*i + offset
			if col >= len(row) {
				continue
			}

			text := strings.TrimSpace(row[col])
			value, ok := new(big.Rat).SetString(text)

			switch {
			case text == "" || text == "-":
				continue
			case !ok:
				s.issue(parsed.Line, "monto inválido %q en %s: se ignora", text, key.Label())

				continue
			case value.Sign() < 0:
				s.issue(parsed.Line, "monto negativo %q en %s: se ignora", text, key.Label())

				continue
			case value.Sign() == 0:
				continue
			}

			*target = value
			any = true
		}

		if amounts.VES != nil || amounts.USD != nil || amounts.COP != nil {
			parsed.Amounts[key] = amounts
		}
	}

	return any
}

// checkPayment avisa de los datos de pago incompletos de una fila con montos.
func (s *Sheet) checkPayment(row Row, hasAmounts bool) {
	if !hasAmounts {
		return
	}

	switch row.Method {
	case "", "EFECTIVO":
	case "TRANSFERENCIA", "PAGO MÓVIL", "PAGO MOVIL":
		if row.Bank == "" || row.Reference == "" || row.PaidOn == "" {
			s.issue(row.Line, "%s pide banco, referencia y fecha de pago", strings.ToLower(row.Method))
		}
	default:
		s.issue(row.Line, "forma de pago desconocida %q (EFECTIVO, TRANSFERENCIA o PAGO MÓVIL)", row.Method)
	}
}
