package legacy

import "strconv"

// Account codes: el libro del tesorero y v4 numeran distinto sus cuentas. Un historial con los códigos
// del libro se traduce a los de v4 antes de mezclarlo con ellos.

// Translation es el resultado de traducir un código del libro.
type Translation struct {
	// V4 son los códigos de v4 a los que corresponde. Con más de uno, el monto debe repartirse entre ellos.
	V4 []string
	// NeedsSplit dice que el libro mezclaba varias cuentas de v4 en una (Convención y/o Moriah) y el
	// monto no se puede separar sin otro dato.
	NeedsSplit bool
}

var codeTranslations = map[string]Translation{
	// Ingresos: lo que cambia de número.
	"I-103": {V4: []string{"I-105"}},                            // Única Sectorial
	"I-104": {V4: []string{"I-106"}},                            // Campamento de Retiros
	"I-105": {V4: []string{"I-103", "I-104"}, NeedsSplit: true}, // Convención y/o Moriah: Sede Nacional y Convención
	"I-106": {V4: []string{"I-107"}},                            // Ofrenda especial recolectada en eventos
	"I-107": {V4: []string{"I-108"}},                            // Ingresos especiales por inversión
	"I-108": {V4: []string{"I-109"}},                            // ABISOP
	"I-109": {V4: []string{"I-110"}},                            // Aportes nacionales o extranjeros
	"I-110": {V4: []string{"I-111"}},                            // Intereses bancarios
	"I-111": {V4: []string{"I-112"}},                            // Otros ingresos no clasificados
	// Egresos: lo que cambia de número.
	"E-124": {V4: []string{"E-126"}}, // Gastos de campamento
	"E-125": {V4: []string{"E-124"}}, // Envío a ABISOP
	"E-126": {V4: []string{"E-125"}}, // Devoluciones
	"E-138": {V4: []string{"E-139"}}, // Asesoría jurídica y contable
	"E-139": {V4: []string{"E-138"}}, // Arriendo, comodato y afines
}

// TranslateCode traduce un código de cuenta del libro del tesorero al de v4. Los códigos que no cambian
// (I-100 a I-102, E-121 a E-123, E-127 a E-137 y E-140 a E-142) se devuelven iguales.
func TranslateCode(code string) Translation {
	if translation, ok := codeTranslations[code]; ok {
		return translation
	}

	return Translation{V4: []string{code}}
}

// V4SectorCodes son las cuentas de v4 para un sector: ingresos I-100 a I-112 y egresos E-121 a E-142. Son las mismas
// de la hoja contabilidad-sectorial.xlsx. La emergencia económica no tiene cuenta propia: v4 la asienta en E-123 con su
// descripción.
func V4SectorCodes() []string {
	var codes []string

	for n := 100; n <= 112; n++ {
		codes = append(codes, "I-"+strconv.Itoa(n))
	}

	for n := 121; n <= 142; n++ {
		codes = append(codes, "E-"+strconv.Itoa(n))
	}

	return codes
}
