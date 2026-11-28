package engine

import (
	"fmt"
	"math/big"
)

// ConceptNucleus es la parte del Poder del Uno que va al Núcleo de Estudio Regional.
const ConceptNucleus = "nucleo_estudio"

// Part es la porción de una ofrenda que llega a un nivel. Concept es la clave de la ofrenda, salvo el
// Núcleo de Estudio Regional, que lleva la suya.
type Part struct {
	Level   Level
	Concept string
	Amount  *big.Rat
}

// step es un paso de la cascada: un porcentaje de lo que dejó el paso anterior.
type step struct {
	level   Level
	concept string
	percent *big.Rat
}

func pct(numerator, denominator int64) *big.Rat {
	return big.NewRat(numerator, denominator)
}

// Cada nivel toma un porcentaje de lo que dejó el anterior y la nación recibe el resto. Sobre el total:
// diezmos 25 / 7,5 / 13,5 / 54 y Poder del Uno 15 / 8,5 / 7,65 / 10,3275 / 58,5225.
var (
	diezmosCascade = []step{
		{LevelSector, string(Diezmos), pct(25, 100)},
		{LevelDistrict, string(Diezmos), pct(10, 100)},
		{LevelRegion, string(Diezmos), pct(20, 100)},
	}
	poderCascade = []step{
		{LevelSector, string(PoderDelUno), pct(15, 100)},
		{LevelDistrict, string(PoderDelUno), pct(10, 100)},
		{LevelRegion, string(PoderDelUno), pct(10, 100)},
		{LevelRegion, ConceptNucleus, pct(15, 100)},
	}
)

// Rules son las decisiones del mes que cambian el reparto: a qué nivel va la convención y cómo se
// llama y a qué nivel va cada colecta temporal.
type Rules struct {
	ConventionLevel Level
	Temporaries     map[Key]Temporary
}

// Distribute reparte el total de una ofrenda, en bolívares, entre los niveles. Las partes suman
// exactamente el total.
func Distribute(key Key, total *big.Rat, rules Rules) ([]Part, error) {
	switch key {
	case Diezmos:
		return cascade(key, total, diezmosCascade), nil
	case PoderDelUno:
		return cascade(key, total, poderCascade), nil
	case UnicaSectorial, CampamentoRetiros, Abisop:
		return whole(LevelSector, string(key), total), nil
	case SedeNacional:
		return whole(LevelNation, string(key), total), nil
	case Convencion:
		if !rules.ConventionLevel.Valid() || rules.ConventionLevel == LevelSector {
			return nil, fmt.Errorf("la convención va al distrito, la región o el nivel nacional; nivel recibido: %q", rules.ConventionLevel)
		}

		return whole(rules.ConventionLevel, string(key), total), nil
	default:
		if !key.IsTemporary() {
			return nil, fmt.Errorf("ofrenda desconocida: %q", key)
		}

		temporary, ok := rules.Temporaries[key]
		if !ok || !temporary.Level.Valid() {
			return nil, fmt.Errorf("la casilla %s no tiene nivel asignado", key.Label())
		}

		return whole(temporary.Level, string(key), total), nil
	}
}

func whole(level Level, concept string, total *big.Rat) []Part {
	return []Part{{Level: level, Concept: concept, Amount: new(big.Rat).Set(total)}}
}

func cascade(key Key, total *big.Rat, steps []step) []Part {
	remainder := new(big.Rat).Set(total)
	parts := make([]Part, 0, len(steps)+1)

	for _, s := range steps {
		share := new(big.Rat).Mul(remainder, s.percent)
		remainder.Sub(remainder, share)
		parts = append(parts, Part{Level: s.level, Concept: s.concept, Amount: share})
	}

	return append(parts, Part{Level: LevelNation, Concept: string(key), Amount: remainder})
}
