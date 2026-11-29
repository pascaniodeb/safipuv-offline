// Package store guarda los datos del tesorero en un solo archivo SQLite. Los montos se guardan como texto
// decimal exacto, nunca como número de coma flotante.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

// schemaV1 es el esquema inicial: meses, ofrendas, plantilla y libro de contabilidad.
const schemaV1 = `
CREATE TABLE months (
	month            TEXT PRIMARY KEY CHECK (month GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]'),
	usd              TEXT NOT NULL DEFAULT '',
	cop              TEXT NOT NULL DEFAULT '',
	convention_level TEXT NOT NULL DEFAULT 'nation' CHECK (convention_level IN ('district','region','nation'))
);
CREATE TABLE temporaries (
	month TEXT NOT NULL REFERENCES months(month),
	key   TEXT NOT NULL,
	name  TEXT NOT NULL,
	level TEXT NOT NULL CHECK (level IN ('sector','district','region','nation')),
	PRIMARY KEY (month, key)
);
CREATE TABLE entries (
	id       INTEGER PRIMARY KEY,
	month    TEXT NOT NULL REFERENCES months(month),
	source   TEXT NOT NULL DEFAULT 'libro' CHECK (source IN ('libro','plantilla')),
	cedula   TEXT NOT NULL DEFAULT '',
	church   TEXT NOT NULL,
	pastor   TEXT NOT NULL,
	original TEXT NOT NULL,
	key      TEXT NOT NULL,
	currency TEXT NOT NULL CHECK (currency IN ('ves','usd','cop')),
	amount   TEXT NOT NULL
);
CREATE INDEX entries_month ON entries(month);
CREATE TABLE report_rows (
	month       TEXT NOT NULL REFERENCES months(month),
	cedula      TEXT NOT NULL,
	position    INTEGER NOT NULL,
	church      TEXT NOT NULL,
	church_code TEXT NOT NULL,
	kind        TEXT NOT NULL,
	pastor      TEXT NOT NULL,
	method      TEXT NOT NULL,
	bank        TEXT NOT NULL,
	reference   TEXT NOT NULL,
	paid_on     TEXT NOT NULL,
	PRIMARY KEY (month, cedula)
);
CREATE TABLE ledger (
	id          INTEGER PRIMARY KEY,
	month       TEXT NOT NULL REFERENCES months(month),
	kind        TEXT NOT NULL,
	code        TEXT NOT NULL,
	v4_codes    TEXT NOT NULL,
	needs_split INTEGER NOT NULL DEFAULT 0,
	description TEXT NOT NULL,
	reference   TEXT NOT NULL,
	ves TEXT NOT NULL, usd TEXT NOT NULL, cop TEXT NOT NULL,
	bal_ves TEXT NOT NULL, bal_usd TEXT NOT NULL, bal_cop TEXT NOT NULL
);
CREATE INDEX ledger_month ON ledger(month);
`

// schemaV2 agrega las emergencias económicas, que se declaran y se revocan sin borrarse.
const schemaV2 = `
CREATE TABLE emergencies (
	id             INTEGER PRIMARY KEY,
	from_month     TEXT NOT NULL CHECK (from_month GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]'),
	to_month       TEXT NOT NULL CHECK (to_month GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]'),
	percent        TEXT NOT NULL,
	levels         TEXT NOT NULL,
	reason         TEXT NOT NULL,
	declared_at    TEXT NOT NULL,
	revoked_at     TEXT,
	revoked_reason TEXT
);
`

// schemaV3 agrega lo que el tesorero asienta a mano (egresos y otros ingresos) y las aperturas que fija él.
const schemaV3 = `
CREATE TABLE postings (
	id         INTEGER PRIMARY KEY,
	month      TEXT NOT NULL REFERENCES months(month),
	code       TEXT NOT NULL,
	reference  TEXT NOT NULL DEFAULT '',
	ves        TEXT NOT NULL DEFAULT '0',
	usd        TEXT NOT NULL DEFAULT '0',
	cop        TEXT NOT NULL DEFAULT '0',
	created_at TEXT NOT NULL
);
CREATE INDEX postings_month ON postings(month);
CREATE TABLE openings (
	month TEXT PRIMARY KEY REFERENCES months(month),
	ves   TEXT NOT NULL,
	usd   TEXT NOT NULL,
	cop   TEXT NOT NULL
);
`

// schemaV4 le da a cada asiento su fecha y su concepto (el detalle que el tesorero llevaba aparte en la hoja de
// control) y agrega el saldo con que arranca cada fondo con destino (ABISOP, campamento y Única Sectorial). El mes de
// apertura de un fondo no apunta a months: puede ser un mes del libro, que se reemplaza al reimportarlo.
const schemaV4 = `
ALTER TABLE postings ADD COLUMN posted_on TEXT CHECK (posted_on IS NULL OR posted_on GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]-[0-3][0-9]');
ALTER TABLE postings ADD COLUMN concept TEXT NOT NULL DEFAULT '';
CREATE TABLE fund_openings (
	fund  TEXT PRIMARY KEY CHECK (fund IN ('abisop','campamento','unica')),
	month TEXT NOT NULL CHECK (month GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]'),
	ves   TEXT NOT NULL,
	usd   TEXT NOT NULL,
	cop   TEXT NOT NULL
);
`

// schemaV5 registra a quién pertenece el programa (sector y tesorero) y le da nombre propio a cada deducción especial:
// la Tesorería Nacional la llamó «Emergencia económica» y mañana puede llamarla de otra forma.
const schemaV5 = `
CREATE TABLE identity (
	id            INTEGER PRIMARY KEY CHECK (id = 1),
	sector_code   TEXT NOT NULL,
	first_names   TEXT NOT NULL,
	last_names    TEXT NOT NULL,
	nationality   TEXT NOT NULL CHECK (nationality IN ('V','E')),
	cedula        TEXT NOT NULL CHECK (cedula GLOB '[0-9]*'),
	registered_at TEXT NOT NULL
);
ALTER TABLE emergencies ADD COLUMN name TEXT NOT NULL DEFAULT '';
`

// schemaV6 lleva los pagos de las deducciones como en v4: la deuda con el distrito, la región y la nación se lleva por
// moneda de origen, y cada renglón de pago dice cuánto de esa deuda se aplica y cuánto se pagó, en la misma moneda o en otra.
// Cada pago deja su asiento (posting_id) y se borra junto con él.
const schemaV6 = `
CREATE TABLE deduction_payments (
	id               INTEGER PRIMARY KEY,
	month            TEXT NOT NULL REFERENCES months(month),
	level            TEXT NOT NULL CHECK (level IN ('district','region','nation')),
	applied_currency TEXT NOT NULL CHECK (applied_currency IN ('ves','usd','cop')),
	applied          TEXT NOT NULL,
	paid_currency    TEXT NOT NULL CHECK (paid_currency IN ('ves','usd','cop')),
	paid             TEXT NOT NULL,
	posting_id       INTEGER NOT NULL REFERENCES postings(id),
	created_at       TEXT NOT NULL
);
CREATE INDEX deduction_payments_month ON deduction_payments(month, level);
CREATE INDEX deduction_payments_posting ON deduction_payments(posting_id);
`

// migrations son los pasos del esquema, en orden: el paso n lleva la base de la versión n-1 a la n.
// schemaV7 guarda los cambios de divisas que el tesorero registra en el mes: entregó un monto en una moneda y recibió
// otro en otra. La caja baja en la entregada y sube en la recibida; no se mezcla con los asientos de las cuentas.
const schemaV7 = `
CREATE TABLE exchanges (
	id            INTEGER PRIMARY KEY,
	month         TEXT NOT NULL REFERENCES months(month),
	date          TEXT NOT NULL,
	from_currency TEXT NOT NULL CHECK (from_currency IN ('ves', 'usd', 'cop')),
	from_amount   TEXT NOT NULL,
	to_currency   TEXT NOT NULL CHECK (to_currency IN ('ves', 'usd', 'cop')),
	to_amount     TEXT NOT NULL,
	description   TEXT NOT NULL,
	created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	CHECK (from_currency <> to_currency)
);
CREATE INDEX exchanges_month_index ON exchanges (month, id);
`

var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7, schemaV8}

// SchemaVersion es la versión del esquema. Una base más nueva que el programa no se abre.
var SchemaVersion = len(migrations)

// Store es la base del tesorero.
type Store struct {
	db   *sql.DB
	path string // ruta del archivo SQLite; vacía para bases en memoria
}

// Open abre (o crea) la base en path. «:memory:» sirve para pruebas.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}

	// Una sola conexión: es un programa de un solo usuario y evita bloqueos entre conexiones.
	db.SetMaxOpenConns(1)

	for _, pragma := range []string{"PRAGMA foreign_keys = ON", "PRAGMA journal_mode = WAL", "PRAGMA busy_timeout = 5000"} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()

			return nil, err
		}
	}

	store := &Store{db: db, path: path}
	if err := store.migrate(); err != nil {
		_ = db.Close()

		return nil, err
	}

	return store, nil
}

// Path devuelve la ruta del archivo SQLite de la base, o vacía si es una base en memoria.
func (s *Store) Path() string { return s.path }

// Close cierra la base.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}

	switch {
	case version > SchemaVersion:
		return fmt.Errorf("la base es de una versión más nueva del programa (%d): actualice safipuv-offline", version)
	case version == SchemaVersion:
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	for step := version; step < SchemaVersion; step++ {
		if _, err := tx.Exec(migrations[step]); err != nil {
			return fmt.Errorf("no se pudo llevar la base a la versión %d: %w", step+1, err)
		}
	}

	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
		return err
	}

	return tx.Commit()
}

// ImportBook reemplaza todo lo que vino del libro del tesorero por lo leído. Es todo o nada: si algo
// falla, la base queda como estaba. Importar dos veces el mismo libro deja el mismo resultado. Los meses
// que ya se cargaron desde la plantilla no se tocan: si el libro trae uno de ellos, se rechaza.
func (s *Store) ImportBook(book *legacy.Book) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	for _, month := range book.Months {
		var loaded int
		if err := tx.QueryRow("SELECT COUNT(*) FROM report_rows WHERE month = ?", month.Month).Scan(&loaded); err != nil {
			return err
		}

		if loaded > 0 {
			return fmt.Errorf("el mes %s ya se cargó desde la plantilla: el libro no lo reemplaza", month.Month)
		}
	}

	const fromPlantilla = "(SELECT DISTINCT month FROM report_rows)"

	// Los meses del libro se reemplazan al reimportarlo. Si alguno tiene asientos o aperturas hechos a mano (de antes de
	// que se rechazaran en esos meses), se dice cuál, en lugar de fallar por una clave foránea.
	held, err := tx.Query(`SELECT month FROM postings WHERE month NOT IN ` + fromPlantilla + `
		UNION SELECT month FROM openings WHERE month NOT IN ` + fromPlantilla + ` ORDER BY month`)
	if err != nil {
		return err
	}

	var withManualEntries []string

	for held.Next() {
		var month string
		if err := held.Scan(&month); err != nil {
			_ = held.Close()

			return err
		}

		withManualEntries = append(withManualEntries, month)
	}

	err = held.Err()

	_ = held.Close()

	if err != nil {
		return err
	}

	if len(withManualEntries) > 0 {
		return fmt.Errorf("los meses %s tienen asientos o aperturas hechos a mano y el libro los reemplazaría: quítelos antes de reimportar", strings.Join(withManualEntries, ", "))
	}

	for _, statement := range []string{
		"DELETE FROM ledger",
		"DELETE FROM entries WHERE source = 'libro'",
		"DELETE FROM temporaries WHERE month NOT IN " + fromPlantilla,
		"DELETE FROM months WHERE month NOT IN " + fromPlantilla,
	} {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}

	for _, month := range book.Months {
		if _, err := tx.Exec("INSERT INTO months(month, usd, cop, convention_level) VALUES (?, ?, ?, ?)",
			month.Month, month.USD, month.COP, string(month.ConventionLevel)); err != nil {
			return err
		}

		for key, temporary := range month.Temporaries {
			if _, err := tx.Exec("INSERT INTO temporaries(month, key, name, level) VALUES (?, ?, ?, ?)",
				month.Month, string(key), temporary.Name, string(temporary.Level)); err != nil {
				return err
			}
		}
	}

	insertEntry, err := tx.Prepare("INSERT INTO entries(month, church, pastor, original, key, currency, amount) VALUES (?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}

	defer func() { _ = insertEntry.Close() }()

	for _, entry := range book.Entries {
		if _, err := insertEntry.Exec(entry.Month, entry.Church, entry.Pastor, entry.Original, string(entry.Key), entry.Currency, entry.Amount); err != nil {
			return err
		}
	}

	for _, row := range book.Ledger {
		split := 0
		if row.NeedsSplit {
			split = 1
		}

		if _, err := tx.Exec(`INSERT INTO ledger(month, kind, code, v4_codes, needs_split, description, reference, ves, usd, cop, bal_ves, bal_usd, bal_cop)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			row.Month, row.Kind, row.Code, strings.Join(row.V4Codes, ","), split, row.Description, row.Reference,
			row.VES, row.USD, row.COP, row.BalVES, row.BalUSD, row.BalCOP); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// MonthSummary resume un mes guardado.
type MonthSummary struct {
	Month   string
	Entries int
	HasRate bool
}

// Months lista los meses guardados, del más antiguo al más reciente.
func (s *Store) Months() ([]MonthSummary, error) {
	rows, err := s.db.Query(`SELECT m.month, m.usd <> '' AND m.cop <> '', COUNT(e.id)
		FROM months m LEFT JOIN entries e ON e.month = m.month GROUP BY m.month ORDER BY m.month`)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var months []MonthSummary

	for rows.Next() {
		var summary MonthSummary
		if err := rows.Scan(&summary.Month, &summary.HasRate, &summary.Entries); err != nil {
			return nil, err
		}

		months = append(months, summary)
	}

	return months, rows.Err()
}

// ErrNoMonth se devuelve cuando el mes pedido no está guardado.
var ErrNoMonth = errors.New("el mes no está en la base")

// Report calcula el reporte mensual de un mes guardado. Cada pareja iglesia y pastor del historial es una
// fila. Sin tasa del mes no se calcula (engine.ErrMissingRate).
func (s *Store) Report(month string) (*engine.Report, error) {
	var usd, cop, convention string

	err := s.db.QueryRow("SELECT usd, cop, convention_level FROM months WHERE month = ?", month).Scan(&usd, &cop, &convention)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNoMonth, month)
	}

	if err != nil {
		return nil, err
	}

	cfg := engine.Config{Rules: engine.Rules{ConventionLevel: engine.Level(convention), Temporaries: map[engine.Key]engine.Temporary{}}}

	if usd != "" {
		cfg.Rates.USD = big.NewRat(0, 1)
		if _, ok := cfg.Rates.USD.SetString(usd); !ok {
			return nil, fmt.Errorf("tasa del dólar inválida en %s: %q", month, usd)
		}
	}

	if cop != "" {
		cfg.Rates.COP = big.NewRat(0, 1)
		if _, ok := cfg.Rates.COP.SetString(cop); !ok {
			return nil, fmt.Errorf("tasa de pesos inválida en %s: %q", month, cop)
		}
	}

	temporaries, err := s.db.Query("SELECT key, name, level FROM temporaries WHERE month = ?", month)
	if err != nil {
		return nil, err
	}

	for temporaries.Next() {
		var key, name, level string
		if err := temporaries.Scan(&key, &name, &level); err != nil {
			_ = temporaries.Close()

			return nil, err
		}

		cfg.Rules.Temporaries[engine.Key(key)] = engine.Temporary{Name: name, Level: engine.Level(level)}
	}

	if err := temporaries.Err(); err != nil {
		return nil, err
	}

	_ = temporaries.Close()

	var (
		pastors []engine.Row
		known   = map[string]bool{}
		merged  = map[[2]string]*engine.Amounts{}
		order   [][2]string
	)

	// Los pastores de la plantilla salen todos, aunque no hayan entregado nada, en el orden de la plantilla.
	listed, err := s.db.Query("SELECT cedula, church, pastor FROM report_rows WHERE month = ? ORDER BY position", month)
	if err != nil {
		return nil, err
	}

	for listed.Next() {
		var id, church, pastor string
		if err := listed.Scan(&id, &church, &pastor); err != nil {
			_ = listed.Close()

			return nil, err
		}

		known[id] = true
		pastors = append(pastors, engine.Row{ID: id, Pastor: pastor, Church: church})
	}

	if err := listed.Err(); err != nil {
		return nil, err
	}

	_ = listed.Close()

	rows, err := s.db.Query("SELECT cedula, church, pastor, key, currency, amount FROM entries WHERE month = ? ORDER BY church, pastor, id", month)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var cedula, church, pastor, key, currency, text string
		if err := rows.Scan(&cedula, &church, &pastor, &key, &currency, &text); err != nil {
			return nil, err
		}

		id := cedula
		if id == "" {
			id = church + "|" + pastor
		}

		if !known[id] {
			known[id] = true
			pastors = append(pastors, engine.Row{ID: id, Pastor: pastor, Church: church})
		}

		slot := [2]string{id, key}
		if merged[slot] == nil {
			merged[slot] = &engine.Amounts{}
			order = append(order, slot)
		}

		value, err := engine.ParseAmount(text)
		if err != nil {
			return nil, err
		}

		target := map[string]**big.Rat{"ves": &merged[slot].VES, "usd": &merged[slot].USD, "cop": &merged[slot].COP}[currency]
		if *target == nil {
			*target = value
		} else {
			*target = new(big.Rat).Add(*target, value)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	entries := make([]engine.Entry, 0, len(order))
	for _, slot := range order {
		entries = append(entries, engine.Entry{RowID: slot[0], Offering: engine.Key(slot[1]), Amounts: *merged[slot]})
	}

	return engine.Build(cfg, pastors, entries)
}

// Ledger devuelve los asientos de la contabilidad del libro, mes por mes, listos para encadenar sus saldos.
func (s *Store) Ledger() ([]accounting.Row, error) {
	rows, err := s.db.Query("SELECT month, kind, code, ves, usd, cop, bal_ves, bal_usd, bal_cop FROM ledger ORDER BY month, id")
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var result []accounting.Row

	for rows.Next() {
		var row accounting.Row

		var text [6]string
		if err := rows.Scan(&row.Month, &row.Kind, &row.Code, &text[0], &text[1], &text[2], &text[3], &text[4], &text[5]); err != nil {
			return nil, err
		}

		var values [6]*big.Rat

		for i, item := range text {
			value, err := engine.ParseAmount(item)
			if err != nil {
				return nil, fmt.Errorf("monto inválido en la contabilidad de %s: %w", row.Month, err)
			}

			values[i] = value
		}

		row.Amount = accounting.Balance{VES: values[0], USD: values[1], COP: values[2]}
		row.Declared = accounting.Balance{VES: values[3], USD: values[4], COP: values[5]}
		result = append(result, row)
	}

	return result, rows.Err()
}
