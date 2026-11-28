// Package legacy lee el libro .xlsm del tesorero (sus tres hojas ocultas) y lo traduce al modelo de
// safipuv-offline. Solo lee: nunca modifica el libro.
package legacy

import (
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

const (
	sheetHistory = "Historial_Meses"
	sheetRates   = "Tasas_Historicas"
	sheetLedger  = "Historial_Contabilidad"
	sheetReport  = "REPORTE MENSUAL"
)

// Severity de un hallazgo al leer el libro.
const (
	SeverityError   = "error" // el dato no se pudo usar
	SeverityWarning = "aviso" // se usó con una suposición que conviene confirmar
)

// Issue es algo que el lector encontró y que el tesorero o el desarrollador debe saber. Nada se
// descarta sin dejar una.
type Issue struct {
	Severity string
	Sheet    string
	Row      int
	Message  string
}

// Entry es una línea de Historial_Meses ya traducida: lo recibido de una ofrenda por un pastor.
type Entry struct {
	Month    string // AAAA-MM
	Church   string
	Pastor   string
	Original string // el nombre de la ofrenda en el libro
	Key      engine.Key
	Currency string // ves, usd o cop
	Amount   string // decimal exacto
}

// MonthConfig son las tasas y las decisiones de un mes.
type MonthConfig struct {
	Month           string
	USD             string // bolívares por dólar; vacío si el mes no tiene tasa
	COP             string // pesos por bolívar
	ConventionLevel engine.Level
	Temporaries     map[engine.Key]engine.Temporary
}

// LedgerRow es una línea de Historial_Contabilidad, con su código del libro y el de v4.
type LedgerRow struct {
	Month                  string
	Kind                   string // INGRESO o EGRESO
	Code                   string // el del libro
	V4Codes                []string
	NeedsSplit             bool
	Description            string
	Reference              string
	VES, USD, COP          string
	BalVES, BalUSD, BalCOP string
}

// Book es lo leído del libro.
type Book struct {
	Year    int
	Entries []Entry
	Months  []MonthConfig
	Ledger  []LedgerRow
	Issues  []Issue
}

var monthNumbers = map[string]int{
	"ENERO": 1, "FEBRERO": 2, "MARZO": 3, "ABRIL": 4, "MAYO": 5, "JUNIO": 6, "JULIO": 7, "AGOSTO": 8,
	"SEPTIEMBRE": 9, "OCTUBRE": 10, "NOVIEMBRE": 11, "DICIEMBRE": 12, "DICIEMBE": 12, // «DICIEMBE» está así en la lista del libro
}

var permanentNames = map[string]engine.Key{
	"DIEZMOS":               engine.Diezmos,
	"PODER DEL UNO":         engine.PoderDelUno,
	"MORIAH SEDE NAC.":      engine.SedeNacional,
	"CONVENCION REG.":       engine.Convencion, // en el libro lleva este nombre aunque la hoja la muestra como convención nacional
	"UNICA SECTORIAL":       engine.UnicaSectorial,
	"CAMPAMENTO DE RETIROS": engine.CampamentoRetiros,
	"ABISOP":                engine.Abisop,
}

// Las colectas temporales del libro, con la casilla que se les da y el nivel al que van completas.
var temporaryNames = map[string]struct {
	slot  int
	name  string
	level engine.Level
}{
	"OFRENDA 1":        {1, "OFRENDA 1", engine.LevelNation},
	"OFRENDA 2":        {2, "OFRENDA 2", engine.LevelNation},
	"EVANGELISMO SEC.": {3, "EVANGELISMO SECTORIAL", engine.LevelSector},
	"OFRENDA REG.":     {4, "OFRENDA REGIONAL", engine.LevelRegion},
}

var currencies = map[string]string{"BS.": "ves", "$": "usd", "PESOS": "cop"}

func clean(text string) string {
	return strings.ToUpper(strings.Join(strings.Fields(text), " "))
}

// MonthID convierte «JULIO» y el año en «2026-07».
func MonthID(year int, label string) (string, bool) {
	number, ok := monthNumbers[clean(label)]
	if !ok {
		return "", false
	}

	return fmt.Sprintf("%04d-%02d", year, number), true
}

// amount valida un monto escrito por Excel (puede venir en notación científica). Vacío o «-» es cero.
func amount(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "-" {
		return "0", true
	}

	if _, ok := new(big.Rat).SetString(raw); !ok {
		return "", false
	}

	return raw, true
}

// Read lee el libro y lo traduce. No devuelve error por datos sucios: los reporta como Issue.
func Read(path string, fallbackYear int) (*Book, error) {
	file, err := excelize.OpenFile(path)
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir el libro: %w", err)
	}

	defer func() { _ = file.Close() }()

	book := &Book{Year: fallbackYear}
	raw := excelize.Options{RawCellValue: true}

	if value, err := file.GetCellValue(sheetReport, "L4", raw); err == nil {
		if year, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && year > 2000 {
			book.Year = year
		}
	}

	if book.Year == 0 {
		return nil, fmt.Errorf("el libro no trae el año (REPORTE MENSUAL!L4) y no se indicó uno")
	}

	months := map[string]*MonthConfig{}
	monthOf := func(id string) *MonthConfig {
		if months[id] == nil {
			months[id] = &MonthConfig{Month: id, ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}}
		}

		return months[id]
	}

	if err := book.readRates(file, monthOf); err != nil {
		return nil, err
	}

	if err := book.readHistory(file, monthOf); err != nil {
		return nil, err
	}

	if err := book.readLedger(file); err != nil {
		return nil, err
	}

	book.finish(months)

	return book, nil
}

func (b *Book) issue(severity, sheet string, row int, format string, args ...any) {
	b.Issues = append(b.Issues, Issue{Severity: severity, Sheet: sheet, Row: row, Message: fmt.Sprintf(format, args...)})
}

func (b *Book) readRates(file *excelize.File, monthOf func(string) *MonthConfig) error {
	rows, err := file.GetRows(sheetRates, excelize.Options{RawCellValue: true})
	if err != nil {
		return fmt.Errorf("el libro no tiene la hoja %s: %w", sheetRates, err)
	}

	for i, row := range rows {
		if i == 0 || len(row) < 3 || strings.TrimSpace(row[0]) == "" {
			continue
		}

		id, ok := MonthID(b.Year, row[0])
		if !ok {
			b.issue(SeverityError, sheetRates, i+1, "mes desconocido «%s» (tasas %s y %s): se ignora la fila", row[0], row[1], row[2])

			continue
		}

		usd, okUSD := amount(row[1])
		cop, okCOP := amount(row[2])

		if !okUSD || !okCOP || usd == "0" || cop == "0" {
			b.issue(SeverityError, sheetRates, i+1, "tasas inválidas para %s: %s y %s", id, row[1], row[2])

			continue
		}

		month := monthOf(id)
		month.USD, month.COP = usd, cop
	}

	return nil
}

func (b *Book) readHistory(file *excelize.File, monthOf func(string) *MonthConfig) error {
	rows, err := file.GetRows(sheetHistory, excelize.Options{RawCellValue: true})
	if err != nil {
		return fmt.Errorf("el libro no tiene la hoja %s: %w", sheetHistory, err)
	}

	for i, row := range rows {
		if i == 0 || len(row) == 0 || strings.TrimSpace(row[0]) == "" {
			continue
		}

		cell := func(n int) string {
			if n < len(row) {
				return strings.TrimSpace(row[n])
			}

			return ""
		}

		id, ok := MonthID(b.Year, cell(0))
		if !ok {
			b.issue(SeverityError, sheetHistory, i+1, "mes desconocido «%s»: línea omitida", cell(0))

			continue
		}

		currency, ok := currencies[clean(cell(4))]
		if !ok {
			b.issue(SeverityError, sheetHistory, i+1, "moneda desconocida «%s»: línea omitida", cell(4))

			continue
		}

		value, ok := amount(cell(5))
		if !ok {
			b.issue(SeverityError, sheetHistory, i+1, "monto inválido «%s»: línea omitida", cell(5))

			continue
		}

		original := clean(cell(3))
		entry := Entry{Month: id, Church: strings.Join(strings.Fields(cell(1)), " "), Pastor: strings.Join(strings.Fields(cell(2)), " "), Original: original, Currency: currency, Amount: value}

		if key, ok := permanentNames[original]; ok {
			entry.Key = key
		} else if temporary, ok := temporaryNames[original]; ok {
			entry.Key = engine.Temporal(temporary.slot)
			monthOf(id).Temporaries[entry.Key] = engine.Temporary{Name: temporary.name, Level: temporary.level}
		} else {
			b.issue(SeverityError, sheetHistory, i+1, "ofrenda desconocida «%s»: línea omitida", cell(3))

			continue
		}

		monthOf(id) // un mes con ofrendas existe aunque el libro no le haya guardado tasa

		b.Entries = append(b.Entries, entry)
	}

	return nil
}

func (b *Book) readLedger(file *excelize.File) error {
	rows, err := file.GetRows(sheetLedger, excelize.Options{RawCellValue: true})
	if err != nil {
		return fmt.Errorf("el libro no tiene la hoja %s: %w", sheetLedger, err)
	}

	for i, row := range rows {
		if i == 0 || len(row) < 8 || strings.TrimSpace(row[0]) == "" {
			continue
		}

		id, ok := MonthID(b.Year, row[0])
		if !ok {
			b.issue(SeverityError, sheetLedger, i+1, "mes desconocido «%s»: línea omitida", row[0])

			continue
		}

		cell := func(n int) string {
			if n < len(row) {
				return strings.TrimSpace(row[n])
			}

			return ""
		}

		numbers := make([]string, 6)
		valid := true

		for n := range numbers {
			value, ok := amount(cell(5 + n))
			if !ok {
				valid = false
			}

			numbers[n] = value
		}

		if !valid {
			b.issue(SeverityError, sheetLedger, i+1, "montos inválidos en la línea de %s: línea omitida", cell(2))

			continue
		}

		code := strings.ToUpper(cell(2))
		translation := TranslateCode(code)

		if translation.NeedsSplit {
			b.issue(SeverityWarning, sheetLedger, i+1, "%s de %s mezcla varias cuentas de v4 (%s): hay que separarla", code, id, strings.Join(translation.V4, " y "))
		}

		b.Ledger = append(b.Ledger, LedgerRow{
			Month: id, Kind: strings.ToUpper(cell(1)), Code: code, V4Codes: translation.V4, NeedsSplit: translation.NeedsSplit,
			Description: cell(3), Reference: cell(4),
			VES: numbers[0], USD: numbers[1], COP: numbers[2], BalVES: numbers[3], BalUSD: numbers[4], BalCOP: numbers[5],
		})
	}

	return nil
}

// finish arma la lista de meses y deja los avisos que dependen de todo el mes.
func (b *Book) finish(months map[string]*MonthConfig) {
	used := map[string]map[engine.Key]bool{}
	convention := map[string]bool{}

	for _, entry := range b.Entries {
		if used[entry.Month] == nil {
			used[entry.Month] = map[engine.Key]bool{}
		}

		if amountIsZero(entry.Amount) {
			continue
		}

		used[entry.Month][entry.Key] = true

		if entry.Key == engine.Convencion {
			convention[entry.Month] = true
		}
	}

	ids := make([]string, 0, len(months))
	for id := range months {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	for _, id := range ids {
		month := months[id]

		if month.USD == "" && len(used[id]) > 0 {
			b.issue(SeverityError, sheetRates, 0, "%s tiene ofrendas pero no tiene tasa: no se puede calcular", id)
		}

		if convention[id] {
			b.issue(SeverityWarning, sheetHistory, 0, "%s: el libro no guarda a qué nivel va la convención; se asume el nivel nacional", id)
		}

		slots := 0

		for key := range used[id] {
			if key.IsTemporary() {
				slots++
			}
		}

		if slots > engine.TemplateSlots {
			b.issue(SeverityWarning, sheetHistory, 0, "%s: %d colectas temporales a la vez; la plantilla solo tiene %d casillas", id, slots, engine.TemplateSlots)
		}

		b.Months = append(b.Months, *month)
	}
}

func amountIsZero(text string) bool {
	value, ok := new(big.Rat).SetString(text)

	return ok && value.Sign() == 0
}

// ApplyConventions fija el nivel de la convención de los meses indicados (AAAA-MM). El libro no lo guarda: se toma de
// v4 o de lo que diga el tesorero. Un mes que el libro no trae es un error.
func (b *Book) ApplyConventions(levels map[string]engine.Level) error {
	for month, level := range levels {
		if !level.Valid() || level == engine.LevelSector {
			return fmt.Errorf("la convención de %s no puede ir a %q: distrito, región o nacional", month, level)
		}

		found := false

		for i := range b.Months {
			if b.Months[i].Month == month {
				b.Months[i].ConventionLevel = level
				found = true
			}
		}

		if !found {
			return fmt.Errorf("el libro no trae el mes %s", month)
		}

		b.dropAssumptionWarning(month)
	}

	return nil
}

// dropAssumptionWarning quita el aviso «se asume la nación» de un mes cuyo nivel ya se fijó: dejarlo sería
// decir algo que ya no es cierto.
func (b *Book) dropAssumptionWarning(month string) {
	prefix := month + ": el libro no guarda a qué nivel va la convención"
	kept := b.Issues[:0]

	for _, issue := range b.Issues {
		if !strings.HasPrefix(issue.Message, prefix) {
			kept = append(kept, issue)
		}
	}

	b.Issues = kept
}
