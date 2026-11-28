package engine

import (
	"testing"
)

func emergency(from, to, percent string, levels ...Level) Emergency {
	return Emergency{From: from, To: to, Percent: rat(percent), Levels: levels}
}

func TestEmergencyValidate(t *testing.T) {
	good := emergency("2026-05", "2026-08", "50", LevelSector, LevelDistrict, LevelRegion)
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}

	bad := map[string]Emergency{
		"mes de inicio raro":      emergency("2026-5", "2026-08", "50", LevelSector),
		"fin antes del inicio":    emergency("2026-08", "2026-05", "50", LevelSector),
		"porcentaje cero":         emergency("2026-05", "2026-08", "0", LevelSector),
		"porcentaje sobre cien":   emergency("2026-05", "2026-08", "100.01", LevelSector),
		"sin niveles":             emergency("2026-05", "2026-08", "50"),
		"la nación no se alcanza": emergency("2026-05", "2026-08", "50", LevelNation),
		"nivel repetido":          emergency("2026-05", "2026-08", "50", LevelSector, LevelSector),
		"sin porcentaje":          {From: "2026-05", To: "2026-08", Levels: []Level{LevelSector}},
	}

	for name, config := range bad {
		if err := config.Validate(); err == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
}

func TestEmergencyCovers(t *testing.T) {
	config := emergency("2026-05", "2026-08", "50", LevelDistrict, LevelRegion)

	for month, want := range map[string]bool{"2026-04": false, "2026-05": true, "2026-08": true, "2026-09": false} {
		if config.Covers(month, LevelDistrict) != want {
			t.Errorf("%s en el distrito: se esperaba %v", month, want)
		}
	}

	if config.Covers("2026-06", LevelSector) {
		t.Error("el sector no estaba entre los niveles alcanzados")
	}
}

// Un millón de bolívares de diezmos y otro de Poder del Uno. La emergencia solo toca los diezmos: el Poder
// del Uno entra al reparto pero no a lo que se redirige.
func TestEmergencyOnlyCountsTheTithes(t *testing.T) {
	cfg := Config{Rates: Rates{USD: rat("1"), COP: rat("1")}, Rules: Rules{ConventionLevel: LevelNation}}
	entries := []Entry{
		{RowID: "V-1", Offering: Diezmos, Amounts: Amounts{VES: rat("1000000")}},
		{RowID: "V-1", Offering: PoderDelUno, Amounts: Amounts{VES: rat("1000000")}},
		{RowID: "V-1", Offering: UnicaSectorial, Amounts: Amounts{VES: rat("200000")}},
	}

	report, err := Build(cfg, []Row{{ID: "V-1"}}, entries)
	if err != nil {
		t.Fatal(err)
	}

	result, err := report.Emergency(emergency("2026-05", "2026-08", "50", LevelSector, LevelDistrict, LevelRegion), "2026-06")
	if err != nil {
		t.Fatal(err)
	}

	if len(result.Lines) != 3 {
		t.Fatalf("niveles: %d", len(result.Lines))
	}

	want := map[Level][3]string{
		// corresponde, se redirige, queda
		LevelSector:   {"600000", "125000", "475000"}, // 250.000 + 150.000 + 200.000 de Única; aporte = 50 % de 250.000
		LevelDistrict: {"160000", "37500", "122500"},  // 75.000 de diezmos + 85.000 de Poder; redirige 50 % de 75.000
		LevelRegion:   {"314775", "67500", "247275"},  // 135.000 + 76.500 + 103.275; redirige 50 % de 135.000
	}

	for _, line := range result.Lines {
		expected := want[line.Level]
		equal(t, string(line.Level)+" corresponde", line.Owed, expected[0])
		equal(t, string(line.Level)+" se redirige", line.Redirected, expected[1])
		equal(t, string(line.Level)+" queda", line.Delivered, expected[2])
	}

	equal(t, "a la nación", result.ToNation, "230000")
}

func TestEmergencyOutsideItsMonthsChangesNothing(t *testing.T) {
	cfg := Config{Rates: Rates{}, Rules: Rules{ConventionLevel: LevelNation}}

	report, err := Build(cfg, []Row{{ID: "V-1"}}, []Entry{{RowID: "V-1", Offering: Diezmos, Amounts: Amounts{VES: rat("1000")}}})
	if err != nil {
		t.Fatal(err)
	}

	result, err := report.Emergency(emergency("2026-05", "2026-08", "50", LevelDistrict), "2026-09")
	if err != nil || len(result.Lines) != 0 || result.ToNation.Sign() != 0 {
		t.Errorf("fuera de sus meses no debía cambiar nada: %+v %v", result, err)
	}

	// Un nivel no alcanzado tampoco.
	result, _ = report.Emergency(emergency("2026-05", "2026-08", "50", LevelDistrict), "2026-06")
	if len(result.Lines) != 1 || result.Lines[0].Level != LevelDistrict {
		t.Errorf("solo debía aparecer el distrito: %+v", result.Lines)
	}

	if _, err := report.Emergency(Emergency{}, "2026-06"); err == nil {
		t.Error("una configuración inválida debía fallar")
	}
}
