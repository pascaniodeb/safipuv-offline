// Package engine reproduce, con aritmética exacta, el cálculo del reporte mensual del tesorero
// sectorial: la conversión de lo recibido a bolívares y su reparto entre sector, distrito, región
// y nación. No lee archivos ni toca la red: recibe datos y devuelve números.
package engine

import (
	"sort"
	"strconv"
	"strings"
)

// Level es el nivel de la iglesia al que llega una parte de una ofrenda.
type Level string

const (
	LevelSector   Level = "sector"
	LevelDistrict Level = "district"
	LevelRegion   Level = "region"
	LevelNation   Level = "nation"
)

// Levels devuelve los cuatro niveles en el orden en que se presentan: de abajo hacia arriba.
func Levels() []Level {
	return []Level{LevelSector, LevelDistrict, LevelRegion, LevelNation}
}

// Valid dice si es uno de los cuatro niveles.
func (l Level) Valid() bool {
	for _, known := range Levels() {
		if l == known {
			return true
		}
	}

	return false
}

// Key identifica una columna de ofrenda del reporte.
type Key string

// Las siete ofrendas permanentes y las tres casillas temporales. Las ofrendas temporales (una colecta
// para un fin puntual, como Evangelismo Sectorial, la Ofrenda Regional o una planta eléctrica) no son
// categorías: se asignan a una de las tres casillas y llevan su propio nombre y nivel (Temporary).
const (
	Diezmos           Key = "diezmos"
	PoderDelUno       Key = "poder_uno"
	SedeNacional      Key = "sede_nacional"
	Convencion        Key = "convencion"
	UnicaSectorial    Key = "unica_sectorial"
	CampamentoRetiros Key = "camp_retiros"
	Abisop            Key = "abisop"
	Temporal1         Key = "temporal_1"
	Temporal2         Key = "temporal_2"
	Temporal3         Key = "temporal_3"
	Temporal4         Key = "temporal_4"
)

// Permanent son las siete ofrendas permanentes, en el orden de v4.
var Permanent = []Key{Diezmos, PoderDelUno, SedeNacional, Convencion, UnicaSectorial, CampamentoRetiros, Abisop}

// TemplateSlots es la cantidad de casillas temporales que caben en la plantilla de importación de reportes.
// El cálculo no tiene ese límite: el historial de mayo y junio de 2026 trae cuatro colectas a la vez.
const TemplateSlots = 4

// Order es el orden de las columnas de la plantilla de importación de reportes: las siete permanentes y las
// cuatro casillas temporales que caben en ella (una plantilla de tres casillas también se acepta).
var Order = []Key{
	Diezmos, PoderDelUno, SedeNacional, Convencion, UnicaSectorial, CampamentoRetiros, Abisop,
	Temporal1, Temporal2, Temporal3, Temporal4,
}

const temporalPrefix = "temporal_"

// Temporal es la clave de la casilla temporal número n (desde 1).
func Temporal(n int) Key {
	return Key(temporalPrefix + strconv.Itoa(n))
}

// Slot es el número de una casilla temporal; 0 si la clave no lo es.
func (k Key) Slot() int {
	number, ok := strings.CutPrefix(string(k), temporalPrefix)
	if !ok {
		return 0
	}

	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || Temporal(n) != k {
		return 0
	}

	return n
}

// IsTemporary dice si la clave es una casilla temporal.
func (k Key) IsTemporary() bool {
	return k.Slot() > 0
}

// Known dice si la clave es una de las siete permanentes o una casilla temporal.
func (k Key) Known() bool {
	for _, permanent := range Permanent {
		if k == permanent {
			return true
		}
	}

	return k.IsTemporary()
}

// orderOf ordena las columnas de un reporte: las siete permanentes y después las casillas temporales
// que se usan, por número. Las tres primeras casillas siempre están, como en la plantilla.
func orderOf(used map[Key]bool) []Key {
	order := append([]Key(nil), Permanent...)
	slots := map[int]bool{1: true, 2: true, 3: true}

	for key := range used {
		if key.IsTemporary() {
			slots[key.Slot()] = true
		}
	}

	numbers := make([]int, 0, len(slots))
	for n := range slots {
		numbers = append(numbers, n)
	}

	sort.Ints(numbers)

	for _, n := range numbers {
		order = append(order, Temporal(n))
	}

	return order
}

// Label es el rótulo oficial de una ofrenda permanente; una temporal toma el de su configuración.
func (k Key) Label() string {
	switch k {
	case Diezmos:
		return "DIEZMOS"
	case PoderDelUno:
		return "EL PODER DEL UNO"
	case SedeNacional:
		return "SEDE NACIONAL"
	case Convencion:
		return "CONVENCIÓN"
	case UnicaSectorial:
		return "ÚNICA SECTORIAL"
	case CampamentoRetiros:
		return "CAMPAMENTO DE RETIROS"
	case Abisop:
		return "ABISOP"
	default:
		if k.IsTemporary() {
			return "OFRENDA " + strconv.Itoa(k.Slot())
		}

		return string(k)
	}
}

// Temporary es la configuración de una casilla temporal para un mes: cómo se llama la colecta y a qué
// nivel va completa.
type Temporary struct {
	Name  string
	Level Level
}
