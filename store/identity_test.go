package store

import (
	"errors"
	"testing"
)

func TestIdentidadSinRegistrarYLuegoRegistrada(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if _, ok, err := db.Identity(); err != nil || ok {
		t.Fatalf("al inicio no hay identidad: ok=%v err=%v", ok, err)
	}

	err = db.SaveIdentity(Identity{SectorCode: "capital_centro_1", FirstNames: " josé  luis ", LastNames: "muñoz pérez", Nationality: "v", Cedula: "12.345.678"})
	if err != nil {
		t.Fatal(err)
	}

	identity, ok, err := db.Identity()
	if err != nil || !ok {
		t.Fatalf("debía haber identidad: ok=%v err=%v", ok, err)
	}

	if identity.FirstNames != "JOSÉ LUIS" || identity.LastNames != "MUÑOZ PÉREZ" || identity.Nationality != "V" || identity.Cedula != "12345678" || identity.FullName() != "JOSÉ LUIS MUÑOZ PÉREZ" {
		t.Fatalf("no se normalizó: %+v", identity)
	}

	first := identity.RegisteredAt

	// Corregir un dato conserva la fecha del primer registro y sigue siendo una sola fila.
	identity.Cedula = "87654321"
	if err := db.SaveIdentity(identity); err != nil {
		t.Fatal(err)
	}

	again, _, _ := db.Identity()
	if again.Cedula != "87654321" || again.RegisteredAt != first {
		t.Fatalf("la corrección debía conservar la fecha de registro: %+v", again)
	}
}

func TestIdentidadRechazaDatosInvalidosCampoPorCampo(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	_, errs := CleanIdentity(Identity{FirstNames: "a", LastNames: "", Nationality: "X", Cedula: "12ab", SectorCode: ""})
	for _, field := range []string{"nombres", "apellidos", "nacionalidad", "cedula", "sector"} {
		if errs[field] == "" {
			t.Errorf("faltó el error de %s: %v", field, errs)
		}
	}

	if err := db.SaveIdentity(Identity{}); !errors.Is(err, ErrIdentityInvalid) {
		t.Fatalf("una identidad vacía debía rechazarse: %v", err)
	}

	if _, ok, _ := db.Identity(); ok {
		t.Fatal("no debía guardarse nada")
	}
}
