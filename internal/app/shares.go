package app

import (
	"math/big"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// ShareLine es lo que una ofrenda (o una parte de ella, como el Núcleo de Estudio) le deja a un nivel, en cada moneda.
type ShareLine struct {
	Key    engine.Key // la ofrenda de donde sale (el Núcleo de Estudio sale del Poder del Uno)
	Label  string
	Amount accounting.Balance
}

// LevelShare es el reparto de un nivel (sector, distrito, región o nacional) con el total de sus deducciones.
type LevelShare struct {
	Level engine.Level
	Label string
	Title string // «Deducciones distritales», como la hoja del tesorero
	Lines []ShareLine
	Total accounting.Balance
}

var shareTitles = map[engine.Level]string{
	engine.LevelSector:   "Deducción sectorial (lo que queda en el sector)",
	engine.LevelDistrict: "Deducciones distritales",
	engine.LevelRegion:   "Deducciones regionales",
	engine.LevelNation:   "Deducciones nacionales",
}

// NucleusLabel es el nombre de la parte del Poder del Uno que va al Núcleo de Estudio Regional.
const NucleusLabel = "Núcleo de estudio regional"

var centavos = big.NewRat(100, 1)

// roundCents redondea al centavo (mitad hacia arriba): el dinero se reparte al centavo.
func roundCents(value *big.Rat) *big.Rat {
	scaled := new(big.Rat).Mul(value, centavos)

	number := new(big.Int).Div(scaled.Num(), scaled.Denom()) // parte entera (piso)
	rest := new(big.Rat).Sub(scaled, new(big.Rat).SetInt(number))

	if rest.Cmp(big.NewRat(1, 2)) >= 0 {
		number.Add(number, big.NewInt(1))
	}

	return new(big.Rat).SetFrac(number, big.NewInt(100))
}

// Shares reparte lo recibido entre los niveles con los mismos porcentajes del motor, pero moneda por moneda, tal como se
// recibió y sin convertir: así lo muestra la hoja del tesorero. Cada parte se redondea al centavo y lo que queda va al
// último paso (el nivel nacional en las cascadas), de modo que las partes de cada ofrenda suman exactamente lo recibido.
func Shares(lines []store.ReceivedLine, rules engine.Rules) ([]LevelShare, error) {
	type slot struct {
		key    engine.Key
		label  string
		amount accounting.Balance
	}

	order := map[engine.Level][]string{}
	byLevel := map[engine.Level]map[string]*slot{}

	for _, level := range engine.Levels() {
		byLevel[level] = map[string]*slot{}
	}

	for _, line := range lines {
		for index, total := range []*big.Rat{line.Amount.VES, line.Amount.USD, line.Amount.COP} {
			if total.Sign() == 0 {
				continue
			}

			// Las planillas pueden traer centésimas de más (pesos que eran dólares convertidos): el dinero se reparte al centavo.
			total = roundCents(total)

			parts, err := engine.Distribute(line.Key, total, rules)
			if err != nil {
				return nil, err
			}

			remainder := new(big.Rat).Set(total)

			for i, part := range parts {
				amount := roundCents(part.Amount)
				if i == len(parts)-1 {
					amount = new(big.Rat).Set(remainder) // lo que queda: las partes suman exactamente lo recibido
				}

				remainder.Sub(remainder, amount)

				label := line.Label
				if part.Concept == engine.ConceptNucleus {
					label = NucleusLabel
				}

				id := string(line.Key) + "|" + part.Concept

				entry := byLevel[part.Level][id]
				if entry == nil {
					entry = &slot{key: line.Key, label: label, amount: accounting.Zero()}
					byLevel[part.Level][id] = entry
					order[part.Level] = append(order[part.Level], id)
				}

				var piece accounting.Balance

				switch index {
				case 0:
					piece = accounting.NewBalance(amount, nil, nil)
				case 1:
					piece = accounting.NewBalance(nil, amount, nil)
				default:
					piece = accounting.NewBalance(nil, nil, amount)
				}

				entry.amount = entry.amount.Plus(piece)
			}
		}
	}

	var shares []LevelShare

	for _, level := range engine.Levels() {
		share := LevelShare{Level: level, Label: LevelLabel(string(level)), Title: shareTitles[level], Total: accounting.Zero()}

		for _, id := range order[level] {
			entry := byLevel[level][id]
			share.Lines = append(share.Lines, ShareLine{Key: entry.key, Label: entry.label, Amount: entry.amount})
			share.Total = share.Total.Plus(entry.amount)
		}

		shares = append(shares, share)
	}

	return shares, nil
}
