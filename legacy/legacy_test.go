package legacy

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

// workbook arma un libro mínimo con las cuatro hojas que lee el lector, sin datos reales.
func workbook(t *testing.T) string {
	t.Helper()

	file := excelize.NewFile()

	sheets := map[string][][]any{
		"REPORTE MENSUAL": {{}, {}, {}, {nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, 2026}},
		"Tasas_Historicas": {
			{"Mes", "Tasa Dólar", "Tasa Pesos"},
			{"ENERO", 390.58, 9.41},
			{"JINIO", 1, 1},
			{"JULIO", 756.71, 4.17},
		},
		"Historial_Meses": {
			{"MES", "IGLESIA", "PASTOR", "OFRENDA", "MONEDA", "MONTO"},
			{"ENERO", "BARRANCAS ", "ANA  PEREZ", "Diezmos", "PESOS", 34000},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Diezmos", "$", 2.5},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Moriah Sede Nac.", "Bs.", 0},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Convencion Reg.", "Bs.", 10},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Evangelismo Sec.", "PESOS", 10000},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Ofrenda Reg.", "PESOS", 20000},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Ofrenda 1", "PESOS", 5000},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Ofrenda 2", "PESOS", 1000},
			{"MARZO", "BARRANCAS", "ANA PEREZ", "Diezmos", "PESOS", 1}, // marzo no tiene tasa
			{"JINIO", "BARRANCAS", "ANA PEREZ", "Diezmos", "PESOS", 1}, // mes mal escrito
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Diezmos", "EUROS", 1}, // moneda desconocida
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Diezmos", "PESOS", "abc"},
			{"ENERO", "BARRANCAS", "ANA PEREZ", "Rifa", "PESOS", 5},
			{"JULIO", "BARRANCAS", "ANA PEREZ", "Abisop", "Bs.", "-"},
		},
		"Historial_Contabilidad": {
			{"MES", "TIPO", "CODIGO", "DESCRIPCION", "REFERENCIA", "BS", "USD", "COP", "SBS", "SUSD", "SCOP"},
			{"ENERO", "INGRESO", "I-105", "CONVENCIÓN Y/O MORIAH", "-", 0, 0, 1915436.65, 118, 17.26, 16797700.87},
			{"ENERO", "EGRESO", "E-125", "ENVÍO ABISOP", "7 RECIBOS", 0, 40, 1514000, 118, 17.26, 16797700.87},
			{"ENERO", "INGRESO", "I-101", "DIEZMOS", "-", 0, 0, "x", 118, 17.26, 16797700.87},
		},
	}

	for name, rows := range sheets {
		if _, err := file.NewSheet(name); err != nil {
			t.Fatal(err)
		}

		for i, row := range rows {
			for j, value := range row {
				if value == nil {
					continue
				}

				cell, _ := excelize.CoordinatesToCellName(j+1, i+1)
				if err := file.SetCellValue(name, cell, value); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	path := filepath.Join(t.TempDir(), "libro.xlsx")
	if err := file.SaveAs(path); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestReadTranslatesTheBookAndReportsEveryProblem(t *testing.T) {
	book, err := Read(workbook(t), 0)
	if err != nil {
		t.Fatal(err)
	}

	if book.Year != 2026 {
		t.Errorf("año: %d", book.Year)
	}

	// 15 líneas de ofrendas, menos las 5 que no se pueden usar: mes mal escrito, moneda, monto y ofrenda desconocidos.
	// Quedan: 8 de enero, 1 de marzo y 1 de julio.
	if len(book.Entries) != 10 {
		t.Errorf("líneas de ofrendas: %d", len(book.Entries))
	}

	keys := map[string]engine.Key{}
	for _, entry := range book.Entries {
		keys[entry.Original] = entry.Key
	}

	want := map[string]engine.Key{
		"DIEZMOS": engine.Diezmos, "MORIAH SEDE NAC.": engine.SedeNacional, "CONVENCION REG.": engine.Convencion,
		"OFRENDA 1": engine.Temporal1, "OFRENDA 2": engine.Temporal2, "EVANGELISMO SEC.": engine.Temporal3, "OFRENDA REG.": engine.Temporal(4),
		"ABISOP": engine.Abisop,
	}

	for name, key := range want {
		if keys[name] != key {
			t.Errorf("%s debía ser %s y es %s", name, key, keys[name])
		}
	}

	// Los nombres se limpian: espacios sobrantes y mayúsculas.
	for _, entry := range book.Entries {
		if entry.Church != "BARRANCAS" || entry.Pastor != "ANA PEREZ" {
			t.Errorf("nombres sin limpiar: %q %q", entry.Church, entry.Pastor)
		}
	}

	problems := map[string]bool{}
	for _, issue := range book.Issues {
		problems[issue.Severity+"|"+issue.Sheet] = true
	}

	for _, expected := range []string{"error|Tasas_Historicas", "error|Historial_Meses", "aviso|Historial_Meses", "aviso|Historial_Contabilidad", "error|Historial_Contabilidad"} {
		if !problems[expected] {
			t.Errorf("faltó el hallazgo %s: %v", expected, book.Issues)
		}
	}

	text := ""
	for _, issue := range book.Issues {
		text += issue.Message + "\n"
	}

	for _, fragment := range []string{"JINIO", "EUROS", "abc", "Rifa", "2026-03 tiene ofrendas pero no tiene tasa", "I-105"} {
		if !strings.Contains(text, fragment) {
			t.Errorf("ningún hallazgo menciona %q:\n%s", fragment, text)
		}
	}

	// Cuatro colectas temporales a la vez caben en las cuatro casillas de la plantilla: ya no hay aviso.
	if strings.Contains(text, "colectas temporales a la vez") {
		t.Errorf("cuatro colectas caben en la plantilla y no debían dar aviso:\n%s", text)
	}
}

func TestReadMonthsCarryRatesAndTemporaries(t *testing.T) {
	book, err := Read(workbook(t), 0)
	if err != nil {
		t.Fatal(err)
	}

	months := map[string]MonthConfig{}
	for _, month := range book.Months {
		months[month.Month] = month
	}

	january := months["2026-01"]
	if january.USD != "390.58" || january.COP != "9.41" || january.ConventionLevel != engine.LevelNation {
		t.Errorf("enero: %+v", january)
	}

	if temporary := january.Temporaries[engine.Temporal3]; temporary.Name != "EVANGELISMO SECTORIAL" || temporary.Level != engine.LevelSector {
		t.Errorf("evangelismo: %+v", temporary)
	}

	if temporary := january.Temporaries[engine.Temporal(4)]; temporary.Name != "OFRENDA REGIONAL" || temporary.Level != engine.LevelRegion {
		t.Errorf("ofrenda regional: %+v", temporary)
	}

	if months["2026-03"].USD != "" {
		t.Error("marzo no tiene tasa y debía quedar vacío, no en 1")
	}
}

func TestReadLedgerKeepsBothCodes(t *testing.T) {
	book, err := Read(workbook(t), 0)
	if err != nil {
		t.Fatal(err)
	}

	// La tercera línea tiene un monto inválido y se omite.
	if len(book.Ledger) != 2 {
		t.Fatalf("líneas de contabilidad: %d", len(book.Ledger))
	}

	if row := book.Ledger[0]; row.Code != "I-105" || !row.NeedsSplit || strings.Join(row.V4Codes, ",") != "I-103,I-104" {
		t.Errorf("I-105: %+v", row)
	}

	if row := book.Ledger[1]; row.Code != "E-125" || row.NeedsSplit || strings.Join(row.V4Codes, ",") != "E-124" {
		t.Errorf("E-125: %+v", row)
	}
}

func TestReadWithoutYearFails(t *testing.T) {
	file := excelize.NewFile()
	for _, name := range []string{"Tasas_Historicas", "Historial_Meses", "Historial_Contabilidad"} {
		if _, err := file.NewSheet(name); err != nil {
			t.Fatal(err)
		}
	}

	path := filepath.Join(t.TempDir(), "sin-anio.xlsx")
	if err := file.SaveAs(path); err != nil {
		t.Fatal(err)
	}

	if _, err := Read(path, 0); err == nil {
		t.Error("un libro sin año y sin año indicado debía fallar")
	}

	if _, err := Read(path, 2026); err != nil {
		t.Errorf("con el año indicado debía leerse: %v", err)
	}
}

func TestTranslateCode(t *testing.T) {
	cases := map[string]string{
		"I-100": "I-100", "I-101": "I-101", "I-102": "I-102", "I-103": "I-105", "I-104": "I-106", "I-106": "I-107", "I-107": "I-108",
		"I-108": "I-109", "I-109": "I-110", "I-110": "I-111", "I-111": "I-112",
		"E-121": "E-121", "E-123": "E-123", "E-124": "E-126", "E-125": "E-124", "E-126": "E-125", "E-127": "E-127", "E-137": "E-137",
		"E-138": "E-139", "E-139": "E-138", "E-140": "E-140", "E-142": "E-142",
	}

	for old, want := range cases {
		translation := TranslateCode(old)
		if len(translation.V4) != 1 || translation.V4[0] != want || translation.NeedsSplit {
			t.Errorf("%s debía traducirse a %s: %+v", old, want, translation)
		}
	}

	split := TranslateCode("I-105")
	if !split.NeedsSplit || strings.Join(split.V4, ",") != "I-103,I-104" {
		t.Errorf("I-105 debía repartirse entre I-103 e I-104: %+v", split)
	}
}

// Ningún código de v4 es destino de dos códigos distintos del libro: la traducción no mezcla cuentas.
func TestTranslationIsInjective(t *testing.T) {
	var old []string

	for n := 100; n <= 111; n++ { // ingresos del libro: I-100 a I-111
		old = append(old, "I-"+strconv.Itoa(n))
	}

	for n := 121; n <= 142; n++ { // egresos del libro: E-121 a E-142
		old = append(old, "E-"+strconv.Itoa(n))
	}

	seen := map[string]string{}

	for _, code := range old {
		for _, target := range TranslateCode(code).V4 {
			if previous, taken := seen[target]; taken {
				t.Errorf("%s y %s van a la misma cuenta %s", previous, code, target)
			}

			seen[target] = code
		}
	}
}

// Todo código al que se traduce el libro existe en el plan de v4: nada de cuentas inventadas.
func TestTranslationTargetsExistInTheV4Chart(t *testing.T) {
	v4 := map[string]bool{}
	for _, code := range V4SectorCodes() {
		v4[code] = true
	}

	if len(v4) != 35 || v4["E-143"] || v4["I-113"] {
		t.Errorf("el plan de sector de v4 es I-100 a I-112 y E-121 a E-142 (35 cuentas): %d", len(v4))
	}

	for n := 100; n <= 111; n++ {
		check(t, v4, "I-"+strconv.Itoa(n))
	}

	for n := 121; n <= 142; n++ {
		check(t, v4, "E-"+strconv.Itoa(n))
	}
}

func check(t *testing.T, v4 map[string]bool, old string) {
	t.Helper()

	for _, target := range TranslateCode(old).V4 {
		if !v4[target] {
			t.Errorf("%s se traduce a %s, que no existe en el plan de v4", old, target)
		}
	}
}

func TestApplyConventions(t *testing.T) {
	book, err := Read(workbook(t), 0)
	if err != nil {
		t.Fatal(err)
	}

	if err := book.ApplyConventions(map[string]engine.Level{"2026-01": engine.LevelRegion}); err != nil {
		t.Fatal(err)
	}

	for _, month := range book.Months {
		want := engine.LevelNation
		if month.Month == "2026-01" {
			want = engine.LevelRegion
		}

		if month.ConventionLevel != want {
			t.Errorf("%s: %s", month.Month, month.ConventionLevel)
		}
	}

	for _, issue := range book.Issues {
		if strings.Contains(issue.Message, "2026-01: el libro no guarda a qué nivel va la convención") {
			t.Errorf("el aviso de enero ya no es cierto: %s", issue.Message)
		}
	}

	if err := book.ApplyConventions(map[string]engine.Level{"2026-12": engine.LevelRegion}); err == nil {
		t.Error("un mes que el libro no trae debía rechazarse")
	}

	if err := book.ApplyConventions(map[string]engine.Level{"2026-01": engine.LevelSector}); err == nil {
		t.Error("la convención no puede ir al sector")
	}
}
