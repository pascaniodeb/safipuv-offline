package store

import (
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/legacy"
)

// Conformidad de punta a punta: importar el libro real del tesorero y calcular julio desde la base debe dar
// lo que dice la hoja REPORTE MENSUAL. Se activa con SAFIPUV_BOOK (el .xlsm) y SAFIPUV_GOLDEN (el JSON de
// tools/extract_golden.py). La hoja no suma Evangelismo Sectorial ni la Ofrenda Regional; el motor sí, y la
// prueba descuenta esas dos del sector y de la región antes de comparar.
func TestRealBookJulyMatchesTheSheet(t *testing.T) {
	bookPath, goldenPath := os.Getenv("SAFIPUV_BOOK"), os.Getenv("SAFIPUV_GOLDEN")
	if bookPath == "" || goldenPath == "" {
		t.Skip("SAFIPUV_BOOK y SAFIPUV_GOLDEN no están definidas: prueba de conformidad omitida")
	}

	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}

	var golden struct {
		Month    string `json:"month"`
		Expected struct {
			Totals map[string]string `json:"totals"`
			Grand  string            `json:"grand"`
			Levels map[string]string `json:"levels"`
			Parts  map[string]string `json:"parts"`
		} `json:"expected"`
	}

	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}

	book, err := legacy.Read(bookPath, 0)
	if err != nil {
		t.Fatal(err)
	}

	db := open(t)
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	report, err := db.Report("2026-07")
	if err != nil {
		t.Fatal(err)
	}

	extraSector := report.Amount(engine.LevelSector, string(engine.Temporal3))
	extraRegion := report.Amount(engine.LevelRegion, string(engine.Temporal(4)))

	tolerance := big.NewRat(1, 200)
	compared := 0

	check := func(label string, got *big.Rat, want string) {
		t.Helper()

		compared++

		diff := new(big.Rat).Sub(got, rat(want))
		if diff.Abs(diff).Cmp(tolerance) > 0 {
			t.Errorf("%s: la hoja dice %s y la base %s", label, want, got.FloatString(4))
		}
	}

	for key, want := range golden.Expected.Totals {
		check("total "+key, report.Totals[engine.Key(key)], want)
	}

	grand := new(big.Rat).Sub(report.Grand, report.Totals[engine.Temporal3])
	grand.Sub(grand, report.Totals[engine.Temporal(4)])
	check("total general (sin las dos colectas que la hoja no suma)", grand, golden.Expected.Grand)

	for level, want := range golden.Expected.Levels {
		got := new(big.Rat).Set(report.ByLevel[engine.Level(level)])

		switch engine.Level(level) {
		case engine.LevelSector:
			got.Sub(got, extraSector)
		case engine.LevelRegion:
			got.Sub(got, extraRegion)
		}

		check("nivel "+level, got, want)
	}

	for part, want := range golden.Expected.Parts {
		level, concept, _ := strings.Cut(part, "/")
		check("parte "+part, report.Amount(engine.Level(level), concept), want)
	}

	t.Logf("%s desde la base: %d valores comparados contra la hoja", golden.Month, compared)
}

// La emergencia económica contra lo que el tesorero realmente envió: de mayo a julio de 2026 la hoja anota en
// E-121 y E-122 lo que recibieron el distrito y la región, ya sin lo redirigido a la nación. El programa debe
// acercarse a esas cifras. La región se compara sin la Ofrenda Regional ni la convención regional, que la hoja
// no mandaba por esa cuenta.
func TestRealBookEmergencyMatchesWhatTheTreasurerSent(t *testing.T) {
	bookPath := os.Getenv("SAFIPUV_BOOK")
	if bookPath == "" {
		t.Skip("SAFIPUV_BOOK no está definida: prueba de conformidad omitida")
	}

	book, err := legacy.Read(bookPath, 0)
	if err != nil {
		t.Fatal(err)
	}

	// El libro no guarda el nivel de la convención; v4 dice que la de junio fue regional.
	if err := book.ApplyConventions(map[string]engine.Level{"2026-06": engine.LevelRegion}); err != nil {
		t.Fatal(err)
	}

	db := open(t)
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	if _, err := db.DeclareEmergency(engine.Emergency{
		From: "2026-05", To: "2026-08", Percent: rat("50"),
		Levels: []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion},
	}, "Pasivos pendientes de la administración anterior"); err != nil {
		t.Fatal(err)
	}

	// Lo que la hoja anota que envió, en pesos: bolívares por la tasa de pesos, dólares por las dos tasas, y los pesos.
	sent := map[string]*big.Rat{}

	for _, row := range book.Ledger {
		if row.Code != "E-121" && row.Code != "E-122" {
			continue
		}

		report, err := db.Report(row.Month)
		if err != nil {
			t.Fatal(err)
		}

		rates := report.Config.Rates
		pesos := new(big.Rat).Mul(rat(row.VES), rates.COP)
		pesos.Add(pesos, new(big.Rat).Mul(new(big.Rat).Mul(rat(row.USD), rates.USD), rates.COP))
		pesos.Add(pesos, rat(row.COP))

		key := row.Month + "/" + row.Code
		if sent[key] == nil {
			sent[key] = new(big.Rat)
		}

		sent[key].Add(sent[key], pesos)
	}

	for _, month := range []string{"2026-05", "2026-06", "2026-07"} {
		report, err := db.Report(month)
		if err != nil {
			t.Fatal(err)
		}

		active, err := db.ActiveEmergency(month)
		if err != nil || active == nil {
			t.Fatalf("%s: la emergencia debía estar vigente: %v", month, err)
		}

		result, err := report.Emergency(*active, month)
		if err != nil {
			t.Fatal(err)
		}

		toPesos := func(ves *big.Rat) *big.Rat { return new(big.Rat).Mul(ves, report.Config.Rates.COP) }

		for _, line := range result.Lines {
			var delivered *big.Rat

			var code string

			switch line.Level {
			case engine.LevelDistrict:
				code, delivered = "E-121", line.Delivered
			case engine.LevelRegion:
				code = "E-122"
				// Solo lo que la hoja mandaba: diezmos, Poder del Uno y núcleo de estudio, menos lo redirigido.
				delivered = new(big.Rat).Sub(new(big.Rat).Add(new(big.Rat).Add(
					report.Amount(engine.LevelRegion, string(engine.Diezmos)), report.Amount(engine.LevelRegion, string(engine.PoderDelUno))),
					report.Amount(engine.LevelRegion, engine.ConceptNucleus)), line.Redirected)
			default:
				continue
			}

			// 0,1 % o 200 pesos: el tesorero redondea lo que envía.
			per := big.NewRat(1000, 1)

			// Junio es el único mes en que el tesorero mandó a la región algo más que sus diezmos y su Poder del Uno:
			// la Ofrenda Regional del mes (40.000 pesos, cuatro aportes de 10.000), confirmado por el dueño. Queda un
			// resto de 4.098 pesos (0,9 %, poco más de un dólar) que no sale de ninguna línea del historial y que solo
			// el tesorero puede explicar. Aquí se exige que junio cuadre con esa colecta incluida, dentro del 1 %, para
			// que el resto no se esconda.
			if month == "2026-06" && code == "E-122" {
				delivered = new(big.Rat).Add(delivered, report.Amount(engine.LevelRegion, string(engine.Temporal(4))))
				per = big.NewRat(100, 1)
			}

			got, want := toPesos(delivered), sent[month+"/"+code]
			diff := new(big.Rat).Sub(got, want)
			diff.Abs(diff)

			tolerance := new(big.Rat).Quo(want, per)
			if tolerance.Cmp(big.NewRat(200, 1)) < 0 {
				tolerance = big.NewRat(200, 1)
			}

			t.Logf("%s %s: el programa %s pesos, la hoja %s (diferencia %s)", month, code, got.FloatString(0), want.FloatString(0), diff.FloatString(0))

			if diff.Cmp(tolerance) > 0 {
				t.Errorf("%s %s: el programa da %s y el tesorero envió %s", month, code, got.FloatString(0), want.FloatString(0))
			}
		}
	}
}

// La cadena de saldos de la contabilidad del libro real, de enero a septiembre de 2026: cada cierre calculado
// es el saldo que el tesorero guardó y cada apertura es el cierre del mes anterior.
func TestRealBookBalanceChainHolds(t *testing.T) {
	bookPath := os.Getenv("SAFIPUV_BOOK")
	if bookPath == "" {
		t.Skip("SAFIPUV_BOOK no está definida: prueba de conformidad omitida")
	}

	book, err := legacy.Read(bookPath, 0)
	if err != nil {
		t.Fatal(err)
	}

	db := open(t)
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Ledger()
	if err != nil {
		t.Fatal(err)
	}

	months, breaks := accounting.Chain(rows)
	for _, item := range breaks {
		t.Errorf("ruptura: %s", item)
	}

	if len(months) != 9 {
		t.Fatalf("meses: %d", len(months))
	}

	// Apertura de enero (constantes del libro) y cierre de septiembre, en pesos.
	// El libro guarda coma flotante de Excel (8610604,719999…): se compara con medio céntimo de tolerancia.
	near := func(got *big.Rat, want string) bool {
		diff := new(big.Rat).Sub(got, rat(want))

		return diff.Abs(diff).Cmp(big.NewRat(1, 200)) <= 0
	}

	if !near(months[0].Opening.COP, "12990299.70") || !near(months[8].Closing.COP, "8610604.72") {
		t.Errorf("apertura de enero %s y cierre de septiembre %s", months[0].Opening.COP.FloatString(4), months[8].Closing.COP.FloatString(4))
	}

	t.Logf("%d meses encadenados sin rupturas", len(months))
}

// Lo sugerido contra lo que el tesorero realmente envió, de mayo a julio de 2026, con la emergencia vigente. Se compara en
// pesos lo que la hoja anota en E-121 y E-122 con las sugerencias a esas cuentas. El distrito debe coincidir. La región
// se compara sin lo que la hoja no mandaba por esa cuenta (la convención regional y la Ofrenda Regional); junio sí mandó
// la Ofrenda Regional, así que en junio se le suma.
func TestRealBookSuggestionsMatchWhatTheTreasurerSent(t *testing.T) {
	bookPath := os.Getenv("SAFIPUV_BOOK")
	if bookPath == "" {
		t.Skip("SAFIPUV_BOOK no está definida: prueba de conformidad omitida")
	}

	book, err := legacy.Read(bookPath, 0)
	if err != nil {
		t.Fatal(err)
	}

	if err := book.ApplyConventions(map[string]engine.Level{"2026-06": engine.LevelRegion}); err != nil {
		t.Fatal(err)
	}

	db := open(t)
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	if _, err := db.DeclareEmergency(engine.Emergency{
		From: "2026-05", To: "2026-08", Percent: rat("50"),
		Levels: []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion},
	}, "Pasivos pendientes de la administración anterior"); err != nil {
		t.Fatal(err)
	}

	sent := map[string]*big.Rat{}

	for _, row := range book.Ledger {
		if row.Code != "E-121" && row.Code != "E-122" {
			continue
		}

		report, err := db.Report(row.Month)
		if err != nil {
			t.Fatal(err)
		}

		rates := report.Config.Rates
		pesos := new(big.Rat).Mul(rat(row.VES), rates.COP)
		pesos.Add(pesos, new(big.Rat).Mul(new(big.Rat).Mul(rat(row.USD), rates.USD), rates.COP))
		pesos.Add(pesos, rat(row.COP))

		key := row.Month + "/" + row.Code
		if sent[key] == nil {
			sent[key] = new(big.Rat)
		}

		sent[key].Add(sent[key], pesos)
	}

	for _, month := range []string{"2026-05", "2026-06", "2026-07"} {
		report, err := db.Report(month)
		if err != nil {
			t.Fatal(err)
		}

		suggestions, err := db.Suggest(month, CurrencyVES)
		if err != nil {
			t.Fatal(err)
		}

		for _, item := range suggestions {
			if item.IsEmergency() || (item.Code != engine.AccountDistrict && item.Code != engine.AccountRegion) {
				continue
			}

			ves := new(big.Rat).Set(item.Amount)

			if item.Code == engine.AccountRegion {
				// Lo que la hoja no mandaba a la región por E-122: todo menos diezmos, Poder del Uno y núcleo de estudio.
				core := new(big.Rat).Add(report.Amount(engine.LevelRegion, string(engine.Diezmos)), report.Amount(engine.LevelRegion, string(engine.PoderDelUno)))
				core.Add(core, report.Amount(engine.LevelRegion, engine.ConceptNucleus))

				others := new(big.Rat).Sub(report.ByLevel[engine.LevelRegion], core)
				ves.Sub(ves, others)

				if month == "2026-06" {
					ves.Add(ves, report.Amount(engine.LevelRegion, string(engine.Temporal(4))))
				}
			}

			got := new(big.Rat).Mul(ves, report.Config.Rates.COP)
			want := sent[month+"/"+item.Code]

			diff := new(big.Rat).Sub(got, want)
			diff.Abs(diff)

			// 0,1 % o 200 pesos; junio en la región, 1 %, por el resto que solo el tesorero puede explicar.
			per := big.NewRat(1000, 1)
			if month == "2026-06" && item.Code == engine.AccountRegion {
				per = big.NewRat(100, 1)
			}

			tolerance := new(big.Rat).Quo(want, per)
			if tolerance.Cmp(big.NewRat(200, 1)) < 0 {
				tolerance = big.NewRat(200, 1)
			}

			t.Logf("%s %s: se sugiere %s pesos y el tesorero envió %s (diferencia %s)", month, item.Code, got.FloatString(0), want.FloatString(0), diff.FloatString(0))

			if diff.Cmp(tolerance) > 0 {
				t.Errorf("%s %s: se sugiere %s y el tesorero envió %s", month, item.Code, got.FloatString(0), want.FloatString(0))
			}
		}
	}
}

// El fondo de ABISOP sobre el libro real, de enero a septiembre de 2026: lo enviado es lo que dice la contabilidad del
// libro (6.604.800 pesos y 756 dólares, con los códigos del libro traducidos a los de v4) y cada mes abre con el cierre
// del anterior. El saldo anterior es el que el tesorero anotó en su hoja de control para el 1 de enero.
func TestRealBookABISOPFundMatchesTheLedger(t *testing.T) {
	bookPath := os.Getenv("SAFIPUV_BOOK")
	if bookPath == "" {
		t.Skip("SAFIPUV_BOOK no está definida: prueba de conformidad omitida")
	}

	book, err := legacy.Read(bookPath, 0)
	if err != nil {
		t.Fatal(err)
	}

	db := open(t)
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	if err := db.SetFundOpening("abisop", "2026-01", bal("0", "213", "818717")); err != nil {
		t.Fatal(err)
	}

	months, err := db.FundStatement("abisop", "2026-09")
	if err != nil || len(months) != 9 {
		t.Fatalf("meses: %d %v", len(months), err)
	}

	sentCOP, sentUSD, receivedCOP, receivedUSD := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)

	for i, month := range months {
		sentCOP.Add(sentCOP, month.Sent.COP)
		sentUSD.Add(sentUSD, month.Sent.USD)
		receivedCOP.Add(receivedCOP, month.Received.COP)
		receivedUSD.Add(receivedUSD, month.Received.USD)

		if i > 0 && (month.Opening.COP.Cmp(months[i-1].Closing.COP) != 0 || month.Opening.USD.Cmp(months[i-1].Closing.USD) != 0) {
			t.Errorf("%s no abre con el cierre del mes anterior", month.Month)
		}
	}

	if sentCOP.Cmp(rat("6604800")) != 0 || sentUSD.Cmp(rat("756")) != 0 {
		t.Errorf("enviado: %s pesos y %s dólares; el libro dice 6604800 y 756", sentCOP.FloatString(2), sentUSD.FloatString(2))
	}

	last := months[len(months)-1]

	wantCOP := new(big.Rat).Sub(new(big.Rat).Add(rat("818717"), receivedCOP), sentCOP)
	wantUSD := new(big.Rat).Sub(new(big.Rat).Add(rat("213"), receivedUSD), sentUSD)

	if last.Closing.COP.Cmp(wantCOP) != 0 || last.Closing.USD.Cmp(wantUSD) != 0 {
		t.Errorf("cierre de septiembre: %s pesos y %s dólares", last.Closing.COP.FloatString(2), last.Closing.USD.FloatString(2))
	}

	t.Logf("ABISOP a septiembre: quedan %s pesos y %s dólares por enviar", last.Closing.COP.FloatString(2), last.Closing.USD.FloatString(2))
}

// La lista de entrega de la Única Sectorial contra el primer bloque de la hoja de control del tesorero, pastor por
// pastor: lo que entregó cada uno en el año y su 50 %. La hoja es la referencia; el programa debe dar lo mismo.
func TestRealBookUnicaPayoutMatchesTheControlSheet(t *testing.T) {
	bookPath := os.Getenv("SAFIPUV_BOOK")
	if bookPath == "" {
		t.Skip("SAFIPUV_BOOK no está definida: prueba de conformidad omitida")
	}

	book, err := legacy.Read(bookPath, 0)
	if err != nil {
		t.Fatal(err)
	}

	db := open(t)
	if err := db.ImportBook(book); err != nil {
		t.Fatal(err)
	}

	payout, err := db.UnicaPayout(2026, nil)
	if err != nil {
		t.Fatal(err)
	}

	// La hoja de control reconoce al pastor por su nombre y no mira la iglesia (sus pastores adjuntos figuran como
	// «PASTOR ADJUNTO»), así que se compara por nombre. Dos pastores con el mismo nombre se sumarían en la hoja: aquí
	// se exige que no los haya, para que la comparación sea de uno a uno.
	byName := map[string]PayoutRow{}

	for _, row := range payout.Rows {
		name := normalize(row.Pastor)
		if _, repeated := byName[name]; repeated {
			t.Fatalf("hay dos pastores con el nombre %q: la comparación con la hoja no sería de uno a uno", name)
		}

		byName[name] = row
	}

	file, err := excelize.OpenFile(bookPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	rows, err := file.GetRows("CONTROL DE UNICA ABISOP Y CAMP", excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatal(err)
	}

	cell := func(row []string, n int) string {
		if n < len(row) {
			return strings.TrimSpace(row[n])
		}

		return ""
	}

	compared := 0

	for i := 4; i < len(rows); i++ { // la fila 5 es la primera de pastores
		row := rows[i]
		church, pastor := cell(row, 1), cell(row, 2)

		if church == "" || pastor == "" {
			continue
		}

		sheetUSD, sheetCOP, halfUSD, halfCOP := rat(orZeroText(cell(row, 3))), rat(orZeroText(cell(row, 4))), rat(orZeroText(cell(row, 5))), rat(orZeroText(cell(row, 6)))
		got, found := byName[normalize(pastor)]

		if !found {
			if sheetUSD.Sign() != 0 || sheetCOP.Sign() != 0 {
				t.Errorf("%s / %s: la hoja tiene %s dólares y %s pesos y el programa no lo encontró", church, pastor, sheetUSD.FloatString(2), sheetCOP.FloatString(2))
			}

			continue
		}

		tolerance := big.NewRat(1, 100)

		for label, pair := range map[string][2]*big.Rat{
			"dólares entregados": {got.Total.USD, sheetUSD}, "pesos entregados": {got.Total.COP, sheetCOP},
			"dólares de la entrega": {got.Share.USD, halfUSD}, "pesos de la entrega": {got.Share.COP, halfCOP},
		} {
			diff := new(big.Rat).Sub(pair[0], pair[1])
			if diff.Abs(diff).Cmp(tolerance) > 0 {
				t.Errorf("%s / %s, %s: el programa da %s y la hoja %s", church, pastor, label, pair[0].FloatString(2), pair[1].FloatString(2))
			}
		}

		compared++
	}

	if compared < 30 {
		t.Fatalf("solo se compararon %d pastores: la hoja de control no se leyó como se esperaba", compared)
	}

	t.Logf("lista de la Única: %d pastores iguales a la hoja de control", compared)
}

func orZeroText(text string) string {
	if text == "" || text == "-" {
		return "0"
	}

	return text
}
