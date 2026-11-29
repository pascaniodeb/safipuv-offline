package app

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// PlantillaOptions son las opciones de la importación de un mes de la plantilla de v4: las
// mismas que acepta el comando import-plantilla de la terminal.
type PlantillaOptions struct {
	File       string         // ruta del .xlsx
	Month      string         // AAAA-MM; vacío para tomar el que trae la plantilla
	USD        string         // bolívares por dólar; vacío para tomar el de la plantilla
	COP        string         // pesos por bolívar; ídem
	Convention string         // district, region o nation
	Levels     string         // nivel de cada casilla temporal, por número: "1=sector,2=region"
	Names      map[int]string // descripción de cada casilla temporal, por número: 1 → «Ofrenda regional»
}

// ImportIssue es un aviso sobre una fila de la plantilla.
type ImportIssue struct {
	Row     int
	Message string
}

// ImportSummary es el resultado de importar un mes: cuántos pastores quedaron y cuántos de
// ellos son creados, actualizados o sin cambios respecto de lo que ya había guardado.
type ImportSummary struct {
	Month     string
	Pastors   int
	Created   int
	Updated   int
	Unchanged int
	Issues    []ImportIssue
}

// preparedImport es una plantilla leída y validada contra lo ya guardado, lista para grabarse o para mostrarse.
type preparedImport struct {
	sheet    *plantilla.Sheet
	settings store.MonthSettings
	summary  *ImportSummary
}

// prepareImport lee y valida la plantilla sin escribir nada: es todo lo que comparten la revisión y la importación.
func prepareImport(db *store.Store, options PlantillaOptions) (*preparedImport, error) {
	if options.File == "" {
		return nil, errors.New("falta el archivo de la plantilla")
	}

	sheet, err := plantilla.Read(options.File)
	if err != nil {
		return nil, err
	}

	if options.Convention == "" && hasConventionAmounts(sheet) {
		return nil, errors.New("la plantilla trae montos de convención: elija a qué nivel van (distrito, región o nacional)")
	}

	settings := store.MonthSettings{
		Month: firstOf(options.Month, sheet.Month), USD: firstOf(options.USD, sheet.USD), COP: firstOf(options.COP, sheet.COP),
		ConventionLevel: engine.Level(options.Convention), TemporaryLevels: map[engine.Key]engine.Level{},
		TemporaryNames: map[engine.Key]string{},
	}

	for number, name := range options.Names {
		if number < 1 || number > engine.TemplateSlots {
			return nil, fmt.Errorf("solo hay %d casillas de ofrenda temporal: %d", engine.TemplateSlots, number)
		}

		settings.TemporaryNames[engine.Temporal(number)] = name
	}

	for _, pair := range strings.Split(options.Levels, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}

		slot, level, ok := strings.Cut(pair, "=")

		number, err := strconv.Atoi(strings.TrimSpace(slot))
		if !ok || err != nil || number < 1 {
			return nil, fmt.Errorf("-levels debe ser como 1=sector,2=region: %q", pair)
		}

		settings.TemporaryLevels[engine.Temporal(number)] = engine.Level(strings.TrimSpace(level))
	}

	summary := &ImportSummary{Month: settings.Month, Pastors: len(sheet.Rows)}

	// La clasificación se hace antes de importar, contra lo que ya está guardado.
	if err := classify(db, settings.Month, sheet, summary); err != nil {
		return nil, err
	}

	for _, issue := range sheet.Issues {
		summary.Issues = append(summary.Issues, ImportIssue{Row: issue.Row, Message: issue.Message})
	}

	return &preparedImport{sheet: sheet, settings: settings, summary: summary}, nil
}

// ImportPlantilla lee la plantilla de v4 y guarda el mes. Es todo o nada, igual que en la
// terminal: un error de datos rechaza el lote entero sin tocar la base.
func ImportPlantilla(db *store.Store, options PlantillaOptions) (*ImportSummary, error) {
	prepared, err := prepareImport(db, options)
	if err != nil {
		return nil, err
	}

	if err := db.ImportPlantilla(prepared.sheet, prepared.settings); err != nil {
		return nil, err
	}

	return prepared.summary, nil
}

// PreviewLine es una ofrenda de la plantilla con lo que trae en cada moneda, para revisarla antes de guardar.
type PreviewLine struct {
	Label string
	Level string // a qué nivel va, solo para la convención y las temporales; vacío en las demás
	Total accounting.Balance
}

// ImportPreview es lo que dirá la importación si se confirma: el mes, las tasas, cuántos pastores y cuánto
// recibió cada ofrenda en cada moneda, sin haber escrito nada.
type ImportPreview struct {
	ImportSummary
	USD      string
	COP      string
	Existing int // pastores que el mes ya tiene guardados: si son más de cero, confirmar reemplaza sus montos
	Lines    []PreviewLine
	Total    accounting.Balance
}

// PreviewPlantilla lee y valida la plantilla igual que ImportPlantilla, pero no guarda nada.
func PreviewPlantilla(db *store.Store, options PlantillaOptions) (*ImportPreview, error) {
	prepared, err := prepareImport(db, options)
	if err != nil {
		return nil, err
	}

	if err := db.CheckPlantilla(prepared.sheet, prepared.settings); err != nil {
		return nil, err
	}

	cedulas, _, err := db.PlantillaState(prepared.settings.Month)
	if err != nil {
		return nil, err
	}

	preview := &ImportPreview{
		ImportSummary: *prepared.summary, USD: commaRate(prepared.settings.USD), COP: commaRate(prepared.settings.COP),
		Existing: len(cedulas), Total: accounting.NewBalance(new(big.Rat), new(big.Rat), new(big.Rat)),
	}

	for _, key := range engine.Order {
		sum := accounting.NewBalance(new(big.Rat), new(big.Rat), new(big.Rat))

		for _, row := range prepared.sheet.Rows {
			amounts := row.Amounts[key]
			sum = accounting.NewBalance(
				new(big.Rat).Add(sum.VES, orZero(amounts.VES)), new(big.Rat).Add(sum.USD, orZero(amounts.USD)), new(big.Rat).Add(sum.COP, orZero(amounts.COP)))
		}

		if sum.VES.Sign() == 0 && sum.USD.Sign() == 0 && sum.COP.Sign() == 0 {
			continue
		}

		line := PreviewLine{Label: previewLabel(key, prepared), Total: sum}
		if level := previewLevel(key, prepared.settings); level != "" {
			line.Level = LevelLabel(level)
		}

		preview.Lines = append(preview.Lines, line)
		preview.Total = accounting.NewBalance(
			new(big.Rat).Add(preview.Total.VES, sum.VES), new(big.Rat).Add(preview.Total.USD, sum.USD), new(big.Rat).Add(preview.Total.COP, sum.COP))
	}

	return preview, nil
}

// previewLabel es el nombre con que la ofrenda se mostrará: el que el tesorero le puso, el de la plantilla o el oficial.
func previewLabel(key engine.Key, prepared *preparedImport) string {
	if name := strings.TrimSpace(prepared.settings.TemporaryNames[key]); name != "" {
		return name
	}

	if name := strings.TrimSpace(prepared.sheet.Names[key]); name != "" {
		return name
	}

	return key.Label()
}

// previewLevel es el nivel al que va una ofrenda que no es fija: la convención y las temporales.
func previewLevel(key engine.Key, settings store.MonthSettings) string {
	switch {
	case key == engine.Convencion:
		return string(settings.ConventionLevel)
	case key.IsTemporary():
		return string(settings.TemporaryLevels[key])
	default:
		return ""
	}
}

// classify cuenta cuántos pastores de la plantilla son nuevos, cuántos ya estaban con otros
// montos y cuántos ya estaban igual.
func classify(db *store.Store, month string, sheet *plantilla.Sheet, summary *ImportSummary) error {
	cedulas, existing, err := db.PlantillaState(month)
	if err != nil {
		return err
	}

	known := make(map[string]bool, len(cedulas))
	for _, cedula := range cedulas {
		known[cedula] = true
	}

	for _, row := range sheet.Rows {
		if !known[row.ID] {
			summary.Created++

			continue
		}

		if sameAmounts(existing[row.ID], row.Amounts) {
			summary.Unchanged++
		} else {
			summary.Updated++
		}
	}

	return nil
}

func sameAmounts(stored map[engine.Key]engine.Amounts, fresh map[engine.Key]engine.Amounts) bool {
	keys := map[engine.Key]bool{}
	for key := range stored {
		keys[key] = true
	}

	for key := range fresh {
		keys[key] = true
	}

	for key := range keys {
		a, b := stored[key], fresh[key]
		for _, pair := range [][2]*big.Rat{{a.VES, b.VES}, {a.USD, b.USD}, {a.COP, b.COP}} {
			if orZero(pair[0]).Cmp(orZero(pair[1])) != 0 {
				return false
			}
		}
	}

	return true
}

func orZero(x *big.Rat) *big.Rat {
	if x == nil {
		return new(big.Rat)
	}

	return x
}

// hasConventionAmounts dice si alguna fila de la plantilla trae montos de la convención.
func hasConventionAmounts(sheet *plantilla.Sheet) bool {
	for _, row := range sheet.Rows {
		amounts, ok := row.Amounts[engine.Convencion]
		if !ok {
			continue
		}

		for _, value := range []*big.Rat{amounts.VES, amounts.USD, amounts.COP} {
			if value != nil && value.Sign() != 0 {
				return true
			}
		}
	}

	return false
}

// commaRate escribe una tasa como se lee en español: 390,58.
func commaRate(rate string) string { return strings.Replace(strings.TrimSpace(rate), ".", ",", 1) }
