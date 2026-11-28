package engine

import "math/big"

// Las cuentas de egreso del plan de sector de v4 con que el sector asienta lo que envía a cada nivel.
const (
	AccountDistrict = "E-121" // DEDUCCIÓN DISTRITAL
	AccountRegion   = "E-122" // DEDUCCIÓN REGIONAL
	AccountNation   = "E-123" // DEDUCCIÓN NACIONAL
)

// EmergencyNote es el principio de la descripción de todo renglón de la emergencia económica, para que no se mezcle
// con la deducción normal en el libro. Es la misma que escribe v4.
const EmergencyNote = "EMERGENCIA ECONÓMICA · "

// Las tres partes de la emergencia que el sector envía a la nación (v4: «PARTE DISTRITAL», «PARTE REGIONAL» y
// «APORTE DEL SECTOR»).
const (
	NoteDistrictPart = EmergencyNote + "PARTE DISTRITAL"
	NoteRegionPart   = EmergencyNote + "PARTE REGIONAL"
	NoteSectorPart   = EmergencyNote + "APORTE DEL SECTOR"
)

// Remittance es un envío que el sector debe hacer: la cuenta de v4 donde se asienta, el nivel al que va y su monto en
// bolívares exactos. Note está vacía en la deducción normal y trae la descripción de v4 en los renglones de la
// emergencia.
type Remittance struct {
	Code   string
	Level  Level
	Note   string
	Amount *big.Rat
}

// IsEmergency dice si el envío es parte de la emergencia económica.
func (r Remittance) IsEmergency() bool { return r.Note != "" }

// Remittances calcula lo que el sector debe enviar con el reparto del mes: al distrito y a la región lo que les
// corresponde menos lo que la emergencia redirige, y a la nación su parte normal. Lo que la emergencia redirige (el de
// cada nivel que alcanza y el aporte del propio sector) también va a la nación, en renglones aparte con su
// descripción. Sin emergencia vigente, el segundo argumento es nil. Un envío en cero no se lista.
func (r *Report) Remittances(emergency *Emergency, month string) ([]Remittance, error) {
	redirected := map[Level]*big.Rat{}

	if emergency != nil {
		result, err := r.Emergency(*emergency, month)
		if err != nil {
			return nil, err
		}

		for _, line := range result.Lines {
			redirected[line.Level] = line.Redirected
		}
	}

	minus := func(level Level) *big.Rat {
		owed := new(big.Rat).Set(r.ByLevel[level])

		if part := redirected[level]; part != nil {
			owed.Sub(owed, part)
		}

		return owed
	}

	candidates := []Remittance{
		{AccountDistrict, LevelDistrict, "", minus(LevelDistrict)},
		{AccountRegion, LevelRegion, "", minus(LevelRegion)},
		{AccountNation, LevelNation, "", new(big.Rat).Set(r.ByLevel[LevelNation])},
	}

	for _, part := range []struct {
		level Level
		note  string
	}{{LevelDistrict, NoteDistrictPart}, {LevelRegion, NoteRegionPart}, {LevelSector, NoteSectorPart}} {
		if amount := redirected[part.level]; amount != nil {
			candidates = append(candidates, Remittance{AccountNation, LevelNation, part.note, new(big.Rat).Set(amount)})
		}
	}

	var remittances []Remittance

	for _, candidate := range candidates {
		if candidate.Amount.Sign() > 0 {
			remittances = append(remittances, candidate)
		}
	}

	return remittances, nil
}
