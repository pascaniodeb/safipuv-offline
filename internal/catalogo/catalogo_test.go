package catalogo

import "testing"

func TestCatalogoTraeLaCadenaCompleta(t *testing.T) {
	regiones := Regiones()
	if len(regiones) != 11 {
		t.Fatalf("debía haber 11 regiones, hay %d", len(regiones))
	}

	sectores := 0

	for _, region := range regiones {
		if region.Codigo == "" || region.Nombre == "" || len(region.Distritos) == 0 {
			t.Errorf("región incompleta: %+v", region)
		}

		for _, distrito := range region.Distritos {
			if len(distrito.Sectores) == 0 {
				t.Errorf("el distrito %s no tiene sectores", distrito.Codigo)
			}

			sectores += len(distrito.Sectores)
		}
	}

	if sectores != 81 {
		t.Errorf("debía haber 81 sectores, hay %d", sectores)
	}
}

func TestUbicarDevuelveRegionDistritoYSector(t *testing.T) {
	ubicacion, ok := Ubicar("capital_centro_1")
	if !ok {
		t.Fatal("capital_centro_1 debía existir")
	}

	if ubicacion.Region.Codigo != "capital" || ubicacion.Distrito.Codigo != "capital_centro" || ubicacion.Sector.Nombre != "CAPITAL CENTRO 1" {
		t.Fatalf("cadena inesperada: %+v", ubicacion)
	}

	if _, ok := Ubicar("no_existe"); ok {
		t.Fatal("un código inventado no debe existir")
	}
}
