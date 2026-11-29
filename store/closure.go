package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/accounting"
)

// ErrMonthClosed se devuelve al intentar cambiar un mes cerrado. Para cambiarlo hay que reabrirlo.
var ErrMonthClosed = errors.New("el mes está cerrado: reábralo para cambiarlo")

// ErrNegativeClosing se devuelve al cerrar un mes que terminaría con saldo negativo en alguna moneda.
var ErrNegativeClosing = errors.New("el mes no puede cerrar con saldo negativo")

// Closure es el cierre de un mes: cuándo se cerró y con qué saldo, que es el que abre el mes siguiente.
type Closure struct {
	Month    string
	ClosedAt time.Time
	Closing  accounting.Balance
}

// closureTriggers arma los disparadores que impiden, en la propia base, escribir en un mes cerrado, sin importar por
// qué camino se intente: lo que la base puede garantizar no se deja solo al código.
func closureTriggers() string {
	type rule struct {
		table  string
		events []string
	}

	rules := []rule{
		{"postings", []string{"INSERT", "UPDATE", "DELETE"}},
		{"exchanges", []string{"INSERT", "UPDATE", "DELETE"}},
		{"deduction_payments", []string{"INSERT", "UPDATE", "DELETE"}},
		{"openings", []string{"INSERT", "UPDATE", "DELETE"}},
		{"report_rows", []string{"INSERT", "UPDATE", "DELETE"}},
		{"entries", []string{"INSERT", "UPDATE", "DELETE"}},
		{"temporaries", []string{"INSERT", "UPDATE", "DELETE"}},
		{"months", []string{"UPDATE"}},
	}

	var script strings.Builder

	for _, r := range rules {
		for _, event := range r.events {
			row := "NEW"
			if event == "DELETE" {
				row = "OLD"
			}

			fmt.Fprintf(&script, `CREATE TRIGGER %s_closed_%s BEFORE %s ON %s
WHEN EXISTS (SELECT 1 FROM month_closures WHERE month = %s.month)
BEGIN SELECT RAISE(ABORT, '%s'); END;
`, r.table, strings.ToLower(event), event, r.table, row, ErrMonthClosed.Error())
		}
	}

	return script.String()
}

// schemaV8 guarda los cierres de mes y los disparadores que los hacen respetar.
var schemaV8 = `
CREATE TABLE month_closures (
	month      TEXT PRIMARY KEY REFERENCES months(month),
	closed_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	ves        TEXT NOT NULL,
	usd        TEXT NOT NULL,
	cop        TEXT NOT NULL
);
` + closureTriggers()

// guardOpen rechaza el cambio si el mes está cerrado. Los disparadores son la garantía; esto da el mensaje claro.
func (s *Store) guardOpen(month string) error {
	var closed int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM month_closures WHERE month = ?", month).Scan(&closed); err != nil {
		return err
	}

	if closed > 0 {
		return ErrMonthClosed
	}

	return nil
}

// monthOf dice a qué mes pertenece una fila de una tabla con columna month; vacío si la fila no existe.
func (s *Store) monthOf(table string, id int64) (string, error) {
	var month string

	err := s.db.QueryRow("SELECT month FROM "+table+" WHERE id = ?", id).Scan(&month) // la tabla es una constante del código
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	return month, err
}

// CloseMonth cierra un mes de la plantilla: guarda su saldo de cierre y bloquea cualquier cambio. El saldo no puede
// ser negativo en ninguna moneda. El mes siguiente abre con este saldo.
func (s *Store) CloseMonth(month string) (*Closure, error) {
	if err := s.guardOpen(month); err != nil {
		return nil, err
	}

	result, err := s.build(month, 0)
	if err != nil {
		return nil, err
	}

	negative := NegativeCurrencies(result.Closing)

	if len(negative) > 0 {
		return nil, fmt.Errorf("%w: hay saldo negativo en %s; registre el cambio de divisas que falta", ErrNegativeClosing, strings.Join(negative, " y "))
	}

	if _, err := s.db.Exec("INSERT INTO month_closures(month, ves, usd, cop) VALUES (?, ?, ?, ?)",
		month, decimal(result.Closing.VES), decimal(result.Closing.USD), decimal(result.Closing.COP)); err != nil {
		return nil, err
	}

	return s.Closure(month)
}

// NegativeCurrencies dice en qué monedas un saldo es negativo, en el orden bolívares, dólares y pesos.
func NegativeCurrencies(balance accounting.Balance) []string {
	var names []string

	for _, item := range []struct {
		name  string
		value *big.Rat
	}{{"bolívares", balance.VES}, {"dólares", balance.USD}, {"pesos", balance.COP}} {
		if item.value != nil && item.value.Sign() < 0 {
			names = append(names, item.name)
		}
	}

	return names
}

// Closure devuelve el cierre de un mes, o nil si está abierto.
func (s *Store) Closure(month string) (*Closure, error) {
	var (
		closedAt, ves, usd, cop string
	)

	err := s.db.QueryRow("SELECT closed_at, ves, usd, cop FROM month_closures WHERE month = ?", month).Scan(&closedAt, &ves, &usd, &cop)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	closing, err := parseBalance(ves, usd, cop)
	if err != nil {
		return nil, err
	}

	when, _ := time.Parse("2006-01-02T15:04:05Z", closedAt)

	return &Closure{Month: month, ClosedAt: when, Closing: closing}, nil
}

// ReopenMonth reabre un mes cerrado para corregirlo. No se puede si el mes siguiente ya está cerrado: su apertura
// salió de este cierre; hay que reabrir primero el siguiente.
func (s *Store) ReopenMonth(month string) error {
	closure, err := s.Closure(month)
	if err != nil {
		return err
	}

	if closure == nil {
		return errors.New("el mes no está cerrado")
	}

	if following, err := s.Closure(nextMonth(month)); err != nil {
		return err
	} else if following != nil {
		return errors.New("el mes siguiente ya está cerrado: reábralo primero")
	}

	_, err = s.db.Exec("DELETE FROM month_closures WHERE month = ?", month)

	return err
}

// ClosedMonths dice qué meses están cerrados.
func (s *Store) ClosedMonths() (map[string]bool, error) {
	rows, err := s.db.Query("SELECT month FROM month_closures")
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	closed := map[string]bool{}

	for rows.Next() {
		var month string
		if err := rows.Scan(&month); err != nil {
			return nil, err
		}

		closed[month] = true
	}

	return closed, rows.Err()
}
