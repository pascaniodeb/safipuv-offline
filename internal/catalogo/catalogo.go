// Package catalogo es la cadena organizacional (región → distrito → sector) que viaja dentro del programa. Se
// exporta de SAFIPUV v4 y no lleva datos personales: solo nombres y códigos de los nodos.
package catalogo

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed catalogo.json
var crudo []byte

// Sector es la hoja de la cadena.
type Sector struct {
	Codigo string `json:"codigo"`
	Nombre string `json:"nombre"`
}

// Distrito agrupa sectores.
type Distrito struct {
	Codigo   string   `json:"codigo"`
	Nombre   string   `json:"nombre"`
	Sectores []Sector `json:"sectores"`
}

// Region agrupa distritos.
type Region struct {
	Codigo    string     `json:"codigo"`
	Nombre    string     `json:"nombre"`
	Distritos []Distrito `json:"distritos"`
}

// Ubicacion es la cadena completa de un sector.
type Ubicacion struct {
	Region   Region
	Distrito Distrito
	Sector   Sector
}

var (
	una       sync.Once
	regiones  []Region
	porCodigo map[string]Ubicacion
)

func cargar() {
	una.Do(func() {
		if err := json.Unmarshal(crudo, &regiones); err != nil {
			panic("catalogo.json inválido: " + err.Error())
		}

		porCodigo = map[string]Ubicacion{}

		for _, region := range regiones {
			for _, distrito := range region.Distritos {
				for _, sector := range distrito.Sectores {
					porCodigo[sector.Codigo] = Ubicacion{Region: region, Distrito: distrito, Sector: sector}
				}
			}
		}
	})
}

// Regiones devuelve el catálogo completo, ordenado por nombre.
func Regiones() []Region {
	cargar()

	return regiones
}

// Ubicar devuelve la cadena de un sector por su código.
func Ubicar(codigoSector string) (Ubicacion, bool) {
	cargar()

	ubicacion, ok := porCodigo[codigoSector]

	return ubicacion, ok
}
