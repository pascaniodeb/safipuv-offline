package engine

import (
	"math/big"
	"testing"
)

// Diezmos por 3000 Bs, con la convención a la región: sector 750, distrito 225, región 405 y nación 1620.
func tithesReport(t *testing.T) *Report {
	t.Helper()

	report, err := Build(
		Config{Rates: Rates{USD: big.NewRat(500, 1), COP: big.NewRat(5, 1)}, Rules: Rules{ConventionLevel: LevelRegion}},
		[]Row{{ID: "1", Pastor: "UNO", Church: "A"}},
		[]Entry{{RowID: "1", Offering: Diezmos, Amounts: Amounts{VES: big.NewRat(3000, 1)}}},
	)
	if err != nil {
		t.Fatal(err)
	}

	return report
}

type want struct {
	code, note, amount string
	level              Level
}

func checkRemittances(t *testing.T, got []Remittance, expected []want) {
	t.Helper()

	if len(got) != len(expected) {
		t.Fatalf("envíos: %d y debían ser %d: %+v", len(got), len(expected), got)
	}

	for i, item := range expected {
		if got[i].Code != item.code || got[i].Note != item.note || got[i].Level != item.level || got[i].Amount.Cmp(MustAmount(item.amount)) != 0 {
			t.Errorf("envío %d: %s «%s» %s a %s, y debía ser %s «%s» %s a %s",
				i+1, got[i].Code, got[i].Note, got[i].Amount.FloatString(4), got[i].Level, item.code, item.note, item.amount, item.level)
		}
	}
}

func TestRemittancesWithoutEmergencyAreWhatEachLevelOwes(t *testing.T) {
	got, err := tithesReport(t).Remittances(nil, "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	checkRemittances(t, got, []want{
		{AccountDistrict, "", "225", LevelDistrict},
		{AccountRegion, "", "405", LevelRegion},
		{AccountNation, "", "1620", LevelNation},
	})
}

func TestRemittancesWithEmergencySplitWhatIsRedirectedToTheNation(t *testing.T) {
	emergency := &Emergency{From: "2026-11", To: "2026-11", Percent: big.NewRat(50, 1), Levels: []Level{LevelSector, LevelDistrict, LevelRegion}}

	got, err := tithesReport(t).Remittances(emergency, "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	// Distrito y región envían la mitad de lo suyo por los diezmos; la otra mitad, y el aporte del sector, van a la nación
	// con la descripción de v4.
	checkRemittances(t, got, []want{
		{AccountDistrict, "", "112.5", LevelDistrict},
		{AccountRegion, "", "202.5", LevelRegion},
		{AccountNation, "", "1620", LevelNation},
		{AccountNation, NoteDistrictPart, "112.5", LevelNation},
		{AccountNation, NoteRegionPart, "202.5", LevelNation},
		{AccountNation, NoteSectorPart, "375", LevelNation},
	})

	// Nada se pierde ni se inventa: lo enviado a cada nivel más lo redirigido es lo debido más el aporte propio del sector.
	sum := new(big.Rat)
	for _, item := range got {
		sum.Add(sum, item.Amount)
	}

	if sum.Cmp(big.NewRat(2625, 1)) != 0 { // 225 + 405 + 1620 + 375
		t.Errorf("suma de envíos: %s", sum.FloatString(4))
	}
}

func TestRemittancesOnlyChangeWhereTheEmergencyReaches(t *testing.T) {
	emergency := Emergency{From: "2026-11", To: "2026-11", Percent: big.NewRat(50, 1), Levels: []Level{LevelDistrict}}

	got, err := tithesReport(t).Remittances(&emergency, "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	checkRemittances(t, got, []want{
		{AccountDistrict, "", "112.5", LevelDistrict},
		{AccountRegion, "", "405", LevelRegion},
		{AccountNation, "", "1620", LevelNation},
		{AccountNation, NoteDistrictPart, "112.5", LevelNation},
	})

	// Fuera de sus meses la emergencia no cambia nada.
	outside, err := tithesReport(t).Remittances(&emergency, "2026-12")
	if err != nil {
		t.Fatal(err)
	}

	checkRemittances(t, outside, []want{
		{AccountDistrict, "", "225", LevelDistrict},
		{AccountRegion, "", "405", LevelRegion},
		{AccountNation, "", "1620", LevelNation},
	})
}

func TestRemittancesSkipLevelsThatReceiveNothing(t *testing.T) {
	report, err := Build(
		Config{Rules: Rules{ConventionLevel: LevelNation}},
		[]Row{{ID: "1", Pastor: "UNO", Church: "A"}},
		[]Entry{{RowID: "1", Offering: UnicaSectorial, Amounts: Amounts{VES: big.NewRat(300, 1)}}},
	)
	if err != nil {
		t.Fatal(err)
	}

	got, err := report.Remittances(nil, "2026-11")
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 0 {
		t.Errorf("la Única se queda en el sector: no hay nada que enviar y salió %+v", got)
	}
}
