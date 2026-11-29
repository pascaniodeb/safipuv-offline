package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
)

var monthShape = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// MonthSettings son las decisiones que la plantilla no trae y que el tesorero toma al importar un mes.
type MonthSettings struct {
	Month           string
	USD             string // bolívares por dólar
	COP             string // pesos por bolívar
	ConventionLevel engine.Level
	// TemporaryLevels dice a qué nivel va completa cada casilla temporal que se use.
	TemporaryLevels map[engine.Key]engine.Level
	// TemporaryNames es la descripción que el tesorero le da a cada casilla temporal («Ofrenda regional»). Si falta, se
	// usa el nombre del encabezado de la plantilla y, sin él, «OFRENDA n».
	TemporaryNames map[engine.Key]string
}

// TemporaryNameMax es el largo máximo de la descripción de una casilla temporal.
const TemporaryNameMax = 60

// decimal escribe un monto exacto como texto, sin ceros de más.
func decimal(value *big.Rat) string {
	text := value.FloatString(20)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}

	return text
}

// ImportPlantilla guarda un mes leído de la plantilla de v4. Es todo o nada y repetible: importar el mismo mes
// otra vez lo reemplaza. Un mes que ya vino del libro no se reemplaza.
func (s *Store) ImportPlantilla(sheet *plantilla.Sheet, settings MonthSettings) error {
	return s.importPlantilla(sheet, settings, false)
}

// CheckPlantilla corre la importación completa dentro de una transacción que siempre se deshace: dice si guardar
// funcionaría, con los mismos errores, sin dejar nada escrito. Sirve para revisar antes de guardar.
func (s *Store) CheckPlantilla(sheet *plantilla.Sheet, settings MonthSettings) error {
	return s.importPlantilla(sheet, settings, true)
}

func (s *Store) importPlantilla(sheet *plantilla.Sheet, settings MonthSettings, dryRun bool) error {
	if err := s.guardOpen(settings.Month); err != nil {
		return err
	}

	if !monthShape.MatchString(settings.Month) {
		return fmt.Errorf("el mes debe ser AAAA-MM: %q", settings.Month)
	}

	if settings.ConventionLevel == "" {
		settings.ConventionLevel = engine.LevelNation
	}

	if settings.ConventionLevel == engine.LevelSector || !settings.ConventionLevel.Valid() {
		return errors.New("la convención va al distrito, la región o el nivel nacional")
	}

	used, needsUSD, needsCOP := usedKeys(sheet)

	if needsUSD && !validRate(settings.USD) {
		return errors.New("hay dólares y falta la tasa del dólar (bolívares por dólar)")
	}

	if needsCOP && !validRate(settings.COP) {
		return errors.New("hay pesos y falta la tasa de pesos (pesos por bolívar)")
	}

	var missing []string

	for _, key := range engine.Order {
		if key.IsTemporary() && used[key] && !settings.TemporaryLevels[key].Valid() {
			missing = append(missing, key.Label())
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("falta el nivel de las colectas temporales: %s", strings.Join(missing, ", "))
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	var fromBook int
	if err := tx.QueryRow("SELECT COUNT(*) FROM entries WHERE month = ? AND source = 'libro'", settings.Month).Scan(&fromBook); err != nil {
		return err
	}

	if fromBook > 0 {
		return fmt.Errorf("el mes %s ya vino del libro del tesorero: la plantilla no lo reemplaza", settings.Month)
	}

	for _, statement := range []string{
		"DELETE FROM entries WHERE month = ? AND source = 'plantilla'",
		"DELETE FROM report_rows WHERE month = ?",
		"DELETE FROM temporaries WHERE month = ?",
	} {
		if _, err := tx.Exec(statement, settings.Month); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`INSERT INTO months(month, usd, cop, convention_level) VALUES (?, ?, ?, ?)
		ON CONFLICT(month) DO UPDATE SET usd = excluded.usd, cop = excluded.cop, convention_level = excluded.convention_level`,
		settings.Month, settings.USD, settings.COP, string(settings.ConventionLevel)); err != nil {
		return err
	}

	for _, key := range engine.Order {
		if !key.IsTemporary() || !used[key] {
			continue
		}

		name := key.Label()
		if custom := sheet.Names[key]; custom != "" {
			name = custom
		}

		if typed := strings.ToUpper(strings.Join(strings.Fields(settings.TemporaryNames[key]), " ")); typed != "" {
			if utf8.RuneCountInString(typed) > TemporaryNameMax {
				return fmt.Errorf("el nombre de la ofrenda %d no puede pasar de %d caracteres", key.Slot(), TemporaryNameMax)
			}

			name = typed
		}

		if _, err := tx.Exec("INSERT INTO temporaries(month, key, name, level) VALUES (?, ?, ?, ?)",
			settings.Month, string(key), name, string(settings.TemporaryLevels[key])); err != nil {
			return err
		}
	}

	for position, row := range sheet.Rows {
		if _, err := tx.Exec(`INSERT INTO report_rows(month, cedula, position, church, church_code, kind, pastor, method, bank, reference, paid_on)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			settings.Month, row.ID, position, row.Church, row.ChurchCode, row.Type, row.Pastor, row.Method, row.Bank, row.Reference, row.PaidOn); err != nil {
			return err
		}

		for _, key := range engine.Order {
			amounts, ok := row.Amounts[key]
			if !ok {
				continue
			}

			for currency, value := range map[string]*big.Rat{"ves": amounts.VES, "usd": amounts.USD, "cop": amounts.COP} {
				if value == nil {
					continue
				}

				if _, err := tx.Exec(`INSERT INTO entries(month, source, cedula, church, pastor, original, key, currency, amount)
					VALUES (?, 'plantilla', ?, ?, ?, ?, ?, ?, ?)`,
					settings.Month, row.ID, row.Church, row.Pastor, key.Label(), string(key), currency, decimal(value)); err != nil {
					return err
				}
			}
		}
	}

	if dryRun {
		return nil
	}

	return tx.Commit()
}

// PlantillaState es lo que ya hay guardado de la plantilla de un mes: las cédulas en su orden y,
// por cada una, lo recibido en cada casilla y moneda. Sirve para comparar una plantilla nueva
// contra lo guardado y decir cuántos pastores crean, cambian o quedan iguales al reimportar.
func (s *Store) PlantillaState(month string) ([]string, map[string]map[engine.Key]engine.Amounts, error) {
	listed, err := s.db.Query("SELECT cedula FROM report_rows WHERE month = ? ORDER BY position", month)
	if err != nil {
		return nil, nil, err
	}

	cedulas := []string{}

	for listed.Next() {
		var cedula string
		if err := listed.Scan(&cedula); err != nil {
			_ = listed.Close()

			return nil, nil, err
		}

		cedulas = append(cedulas, cedula)
	}

	if err := listed.Err(); err != nil {
		_ = listed.Close()

		return nil, nil, err
	}

	_ = listed.Close()

	amounts := map[string]map[engine.Key]engine.Amounts{}

	rows, err := s.db.Query("SELECT cedula, key, currency, amount FROM entries WHERE month = ? AND source = 'plantilla'", month)
	if err != nil {
		return nil, nil, err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var cedula, key, currency, text string
		if err := rows.Scan(&cedula, &key, &currency, &text); err != nil {
			return nil, nil, err
		}

		value, err := engine.ParseAmount(text)
		if err != nil {
			return nil, nil, fmt.Errorf("monto inválido en %s: %w", month, err)
		}

		byKey := amounts[cedula]
		if byKey == nil {
			byKey = map[engine.Key]engine.Amounts{}
			amounts[cedula] = byKey
		}

		amounts[cedula][engine.Key(key)] = addAmount(byKey[engine.Key(key)], currency, value)
	}

	return cedulas, amounts, rows.Err()
}

func addAmount(current engine.Amounts, currency string, value *big.Rat) engine.Amounts {
	target := map[string]**big.Rat{"ves": &current.VES, "usd": &current.USD, "cop": &current.COP}[currency]
	if *target == nil {
		*target = value
	} else {
		*target = new(big.Rat).Add(*target, value)
	}

	return current
}

func validRate(text string) bool {
	value, ok := new(big.Rat).SetString(text)

	return ok && value.Sign() > 0
}

// usedKeys dice qué ofrendas traen montos y en qué monedas hay que convertir.
func usedKeys(sheet *plantilla.Sheet) (used map[engine.Key]bool, needsUSD, needsCOP bool) {
	used = map[engine.Key]bool{}

	for _, row := range sheet.Rows {
		for key, amounts := range row.Amounts {
			used[key] = true
			needsUSD = needsUSD || amounts.USD != nil
			needsCOP = needsCOP || amounts.COP != nil
		}
	}

	return used, needsUSD, needsCOP
}

// RosterRow es un pastor de la lista más reciente de la plantilla.
type RosterRow struct {
	Church, ChurchCode, Cedula, Kind, Pastor string
}

// Roster devuelve los pastores del último mes cargado con la plantilla, en su orden, y ese mes. Sirve para que la
// plantilla del mes siguiente salga con los pastores ya escritos. Sin ninguno cargado, devuelve una lista vacía.
func (s *Store) Roster() ([]RosterRow, string, error) {
	var month sql.NullString
	if err := s.db.QueryRow("SELECT MAX(month) FROM report_rows").Scan(&month); err != nil {
		return nil, "", err
	}

	if !month.Valid {
		return nil, "", nil
	}

	rows, err := s.db.Query("SELECT church, church_code, cedula, kind, pastor FROM report_rows WHERE month = ? ORDER BY position", month.String)
	if err != nil {
		return nil, "", err
	}

	defer func() { _ = rows.Close() }()

	var roster []RosterRow

	for rows.Next() {
		var row RosterRow
		if err := rows.Scan(&row.Church, &row.ChurchCode, &row.Cedula, &row.Kind, &row.Pastor); err != nil {
			return nil, "", err
		}

		roster = append(roster, row)
	}

	return roster, month.String, rows.Err()
}
