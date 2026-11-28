package store

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
)

// OfferingRow es lo que un pastor entregó de una ofrenda en el año, mes por mes, en las monedas en que lo entregó.
type OfferingRow struct {
	ID      string // la cédula; en el historial del libro, su nombre
	Cedula  string // la cédula, vacía si el historial del libro no la trae
	Church  string
	Pastor  string
	ByMonth map[string]accounting.Balance
	Total   accounting.Balance
}

// OfferingMatrix es una ofrenda de un año por pastor y por mes. Reemplaza la hoja «Fondos Anexos» del libro: no guarda
// nada, se arma con los reportes ya cargados. Solo salen los pastores que entregaron algo de esa ofrenda.
type OfferingMatrix struct {
	Key    engine.Key
	Names  []string // los nombres que tuvo la casilla, si es temporal
	Year   int
	Months []string // los doce meses del año, AAAA-MM
	Rows   []OfferingRow
	Totals map[string]accounting.Balance // por mes
	Total  accounting.Balance
}

// normalize deja un nombre comparable: sin espacios de más y en mayúsculas.
func normalize(text string) string { return strings.ToUpper(strings.Join(strings.Fields(text), " ")) }

// OfferingMatrix arma la matriz de una ofrenda en un año.
func (s *Store) OfferingMatrix(key engine.Key, year int) (*OfferingMatrix, error) {
	if !key.Known() {
		return nil, fmt.Errorf("ofrenda desconocida: %q (use una de las permanentes, como diezmos, o temporal_1, temporal_2…)", key)
	}

	if year < 2000 || year > 2100 {
		return nil, fmt.Errorf("el año debe estar entre 2000 y 2100: %d", year)
	}

	matrix := &OfferingMatrix{Key: key, Year: year, Totals: map[string]accounting.Balance{}, Total: accounting.Zero()}
	for month := 1; month <= 12; month++ {
		matrix.Months = append(matrix.Months, fmt.Sprintf("%04d-%02d", year, month))
	}

	rows, err := s.db.Query(`SELECT month, cedula, church, pastor, currency, amount FROM entries
		WHERE key = ? AND month >= ? AND month <= ? ORDER BY month, id`, string(key), matrix.Months[0], matrix.Months[11])
	if err != nil {
		return nil, err
	}

	type line struct {
		month, cedula, church, pastor string
		amount                        accounting.Balance
	}

	var lines []line

	// La persona es su cédula; en el historial del libro, que no la trae, es su nombre. La iglesia no la identifica: un
	// pastor adjunto aparece en el libro con la iglesia «PASTOR ADJUNTO» (en cero) y con la que sirve.
	//
	// Dos casos ambiguos no se resuelven por el nombre:
	//   - un nombre de la plantilla con dos cédulas distintas: los renglones del libro con ese nombre no se le atribuyen
	//     a ninguna;
	//   - un nombre que en un mismo mes entrega en dos iglesias distintas, con monto en las dos: son dos personas
	//     (un adjunto solo tiene un renglón con monto), y cada una se identifica por su iglesia y su nombre.
	cedulaOf := map[string]string{}
	ambiguous := map[string]bool{}
	churchesGiving := map[string]map[string]bool{} // mes y nombre → iglesias donde entregó algo

	gaveSomething := func(amount accounting.Balance) bool {
		return amount.VES.Sign() != 0 || amount.USD.Sign() != 0 || amount.COP.Sign() != 0
	}

	for rows.Next() {
		var item line

		var currency, text string
		if err := rows.Scan(&item.month, &item.cedula, &item.church, &item.pastor, &currency, &text); err != nil {
			return nil, err
		}

		item.cedula = strings.ToUpper(strings.TrimSpace(item.cedula))

		value, err := engine.ParseAmount(text)
		if err != nil {
			return nil, err
		}

		item.amount = inCurrency(currency, value)
		lines = append(lines, item)

		name := normalize(item.pastor)

		if item.cedula != "" {
			if known, ok := cedulaOf[name]; ok && known != item.cedula {
				ambiguous[name] = true
			}

			cedulaOf[name] = item.cedula
		}

		if item.cedula == "" && gaveSomething(item.amount) {
			slot := item.month + "|" + name
			if churchesGiving[slot] == nil {
				churchesGiving[slot] = map[string]bool{}
			}

			churchesGiving[slot][normalize(item.church)] = true
		}
	}

	// La consulta termina antes de las demás: la base usa una sola conexión.
	err = rows.Err()

	_ = rows.Close()

	if err != nil {
		return nil, err
	}

	// Una casilla temporal puede haber guardado colectas distintas en meses distintos: se listan sus nombres, del primero
	// en usarse al último, para que quien lee la tabla lo sepa.
	if key.IsTemporary() {
		names, err := s.db.Query(`SELECT name FROM temporaries WHERE key = ? AND month >= ? AND month <= ?
			GROUP BY name ORDER BY MIN(month), name`, string(key), matrix.Months[0], matrix.Months[11])
		if err != nil {
			return nil, err
		}

		for names.Next() {
			var name string
			if err := names.Scan(&name); err != nil {
				_ = names.Close()

				return nil, err
			}

			matrix.Names = append(matrix.Names, name)
		}

		err = names.Err()

		_ = names.Close()

		if err != nil {
			return nil, err
		}
	}

	homonyms := map[string]bool{}

	for slot, churches := range churchesGiving {
		if len(churches) > 1 {
			_, name, _ := strings.Cut(slot, "|")
			homonyms[name] = true
		}
	}

	byID := map[string]*OfferingRow{}
	shown := map[string]bool{} // las filas cuya iglesia ya viene de un mes con entrega

	for _, item := range lines {
		name := normalize(item.pastor)

		id := item.cedula

		switch {
		case id != "":
		case homonyms[name]:
			id = normalize(item.church) + "|" + name
		case !ambiguous[name] && cedulaOf[name] != "":
			id = cedulaOf[name]
		default:
			id = name
		}

		row := byID[id]
		if row == nil {
			row = &OfferingRow{ID: id, ByMonth: map[string]accounting.Balance{}, Total: accounting.Zero()}
			byID[id] = row
		}

		if item.cedula != "" {
			row.Cedula = item.cedula
		}

		// Se muestra el nombre y la iglesia del mes más reciente en que entregó algo.
		gave := gaveSomething(item.amount)
		if gave || !shown[id] {
			row.Church, row.Pastor = item.church, item.pastor
			shown[id] = shown[id] || gave
		}

		current, ok := row.ByMonth[item.month]
		if !ok {
			current = accounting.Zero()
		}

		row.ByMonth[item.month] = current.Plus(item.amount)
		row.Total = row.Total.Plus(item.amount)

		total, ok := matrix.Totals[item.month]
		if !ok {
			total = accounting.Zero()
		}

		matrix.Totals[item.month] = total.Plus(item.amount)
		matrix.Total = matrix.Total.Plus(item.amount)
	}

	for _, row := range byID {
		// Un pastor que figura con montos en cero (el libro lo lista siempre) no entregó nada: no sale.
		if row.Total.VES.Sign() == 0 && row.Total.USD.Sign() == 0 && row.Total.COP.Sign() == 0 {
			continue
		}

		matrix.Rows = append(matrix.Rows, *row)
	}

	sort.Slice(matrix.Rows, func(i, j int) bool {
		a, b := matrix.Rows[i], matrix.Rows[j]
		if x, y := normalize(a.Church), normalize(b.Church); x != y {
			return x < y
		}

		if x, y := normalize(a.Pastor), normalize(b.Pastor); x != y {
			return x < y
		}

		return a.ID < b.ID
	})

	return matrix, nil
}

// PayoutRow es lo que le toca a un pastor de la Única Sectorial del año.
type PayoutRow struct {
	ID     string
	Cedula string // vacía si el historial del libro no la trae
	Church string
	Pastor string
	Total  accounting.Balance // lo que entregó en el año
	Share  accounting.Balance // la parte que se le entrega, a centavos
}

// Payout es la lista de entrega de la Única Sectorial de un año.
type Payout struct {
	Year    int
	Percent *big.Rat
	Rows    []PayoutRow
	Total   accounting.Balance
	Share   accounting.Balance // suma de lo que muestra cada fila
}

// UnicaPayout arma la lista de lo que se entrega a cada pastor de la Única Sectorial que recogió en el año (el 50 % por
// regla, una vez al año). Reemplaza el primer bloque de la hoja de control. Cada parte se redondea a centavos, y el total
// es la suma de lo que muestra cada fila, para que la lista que se firma cuadre. Si el porcentaje es nil, es el 50 %.
func (s *Store) UnicaPayout(year int, percent *big.Rat) (*Payout, error) {
	if percent == nil {
		percent = big.NewRat(50, 1)
	}

	if percent.Sign() <= 0 || percent.Cmp(big.NewRat(100, 1)) > 0 {
		return nil, errors.New("el porcentaje debe ser mayor que 0 y no pasar de 100")
	}

	matrix, err := s.OfferingMatrix(engine.UnicaSectorial, year)
	if err != nil {
		return nil, err
	}

	fraction := new(big.Rat).Quo(percent, big.NewRat(100, 1))
	half := func(value *big.Rat) *big.Rat { return cents(new(big.Rat).Mul(value, fraction)) }

	payout := &Payout{Year: year, Percent: percent, Total: matrix.Total, Share: accounting.Zero()}

	for _, row := range matrix.Rows {
		share := accounting.NewBalance(half(row.Total.VES), half(row.Total.USD), half(row.Total.COP))
		payout.Rows = append(payout.Rows, PayoutRow{ID: row.ID, Cedula: row.Cedula, Church: row.Church, Pastor: row.Pastor, Total: row.Total, Share: share})
		payout.Share = payout.Share.Plus(share)
	}

	return payout, nil
}
