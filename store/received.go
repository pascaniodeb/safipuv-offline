package store

import (
	"fmt"
	"sort"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
)

// ReceivedLine es lo que entregaron los pastores de una ofrenda en el mes, en cada moneda en que lo entregaron.
type ReceivedLine struct {
	Key    engine.Key
	Label  string
	Amount accounting.Balance
}

// Received devuelve, por ofrenda, lo recibido en el mes en la moneda original (sin convertir) y el total de cada
// moneda. Sirve para cuadrar el reporte contra la planilla y contra el efectivo y los depósitos. Solo salen las
// ofrendas con algún monto, en el orden de la plantilla y con el nombre que tuvieron en ese mes.
func (s *Store) Received(month string) ([]ReceivedLine, accounting.Balance, error) {
	total := accounting.Zero()

	names := map[engine.Key]string{}

	named, err := s.db.Query("SELECT key, name FROM temporaries WHERE month = ?", month)
	if err != nil {
		return nil, total, err
	}

	for named.Next() {
		var key, name string
		if err := named.Scan(&key, &name); err != nil {
			_ = named.Close()

			return nil, total, err
		}

		names[engine.Key(key)] = name
	}

	if err := named.Err(); err != nil {
		_ = named.Close()

		return nil, total, err
	}

	_ = named.Close()

	rows, err := s.db.Query("SELECT key, currency, amount FROM entries WHERE month = ?", month)
	if err != nil {
		return nil, total, err
	}

	defer func() { _ = rows.Close() }()

	byKey := map[engine.Key]accounting.Balance{}

	for rows.Next() {
		var key, currency, text string
		if err := rows.Scan(&key, &currency, &text); err != nil {
			return nil, total, err
		}

		value, err := engine.ParseAmount(text)
		if err != nil {
			return nil, total, fmt.Errorf("monto guardado inválido en %s: %w", month, err)
		}

		line, ok := byKey[engine.Key(key)]
		if !ok {
			line = accounting.Zero()
		}

		byKey[engine.Key(key)] = line.Plus(inCurrency(currency, value))
	}

	if err := rows.Err(); err != nil {
		return nil, total, err
	}

	// Primero el orden de la plantilla; después cualquier otra casilla temporal que el mes haya usado.
	keys := append([]engine.Key{}, engine.Order...)
	known := map[engine.Key]bool{}

	for _, key := range keys {
		known[key] = true
	}

	var extra []engine.Key

	for key := range byKey {
		if !known[key] {
			extra = append(extra, key)
		}
	}

	sort.Slice(extra, func(a, b int) bool { return extra[a].Slot() < extra[b].Slot() })

	var lines []ReceivedLine

	for _, key := range append(keys, extra...) {
		amount, ok := byKey[key]
		if !ok || (amount.VES.Sign() == 0 && amount.USD.Sign() == 0 && amount.COP.Sign() == 0) {
			continue
		}

		label := key.Label()
		if name := names[key]; name != "" {
			label = name
		}

		lines = append(lines, ReceivedLine{Key: key, Label: label, Amount: amount})
		total = total.Plus(amount)
	}

	return lines, total, nil
}
