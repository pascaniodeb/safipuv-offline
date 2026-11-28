package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
)

// fourOfferingsFile arma una plantilla del mes con montos en la primera y en la cuarta ofrenda temporal; la primera
// lleva un título propio en su encabezado.
func fourOfferingsFile(t *testing.T) string {
	t.Helper()

	data, err := plantilla.WriteTemplate(plantilla.TemplateOptions{Month: "2026-05", Rows: []plantilla.TemplateRow{
		{Church: "A", Code: "C1", Cedula: "10133547", Kind: "Titular", Pastor: "ANA"},
		{Church: "A", Code: "C1", Cedula: "21551267", Kind: "Adjunto", Pastor: "JUAN"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	_ = file.SetCellValue("REPORTES", "AF1", "OFRENDA REGIONAL") // título propio de la ofrenda 1
	_ = file.SetCellValue("REPORTES", "AH3", 30000)              // ofrenda 1, pesos
	_ = file.SetCellValue("REPORTES", "AQ3", 45000)              // ofrenda 4, pesos
	_ = file.SetCellValue("REPORTES", "AQ4", 5000)

	path := filepath.Join(t.TempDir(), "cuatro.xlsx")
	if err := file.SaveAs(path); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestImportarConCuatroOfrendasDescripcionYNivelPorCasilla(t *testing.T) {
	db := openDB(t)

	summary, err := ImportPlantilla(db, PlantillaOptions{
		File: fourOfferingsFile(t), COP: "5", USD: "500", Convention: "nation",
		Levels: "1=region,4=sector",
		Names:  map[int]string{4: "  ofrenda   de la convención regional "},
	})
	if err != nil || summary.Pastors != 2 || len(summary.Issues) != 0 {
		t.Fatalf("importar: %+v %v", summary, err)
	}

	// La cuarta casilla toma la descripción escrita al importar, normalizada y en mayúsculas.
	fourth, err := db.OfferingMatrix(engine.Temporal4, 2026)
	if err != nil || len(fourth.Rows) != 2 || len(fourth.Names) != 1 || fourth.Names[0] != "OFRENDA DE LA CONVENCIÓN REGIONAL" {
		t.Fatalf("la cuarta ofrenda debía llevar su descripción: %+v %v", fourth.Names, err)
	}

	// La primera conserva el título del encabezado cuando no se escribe otra descripción.
	first, err := db.OfferingMatrix(engine.Temporal1, 2026)
	if err != nil || len(first.Names) != 1 || first.Names[0] != "OFRENDA REGIONAL" {
		t.Fatalf("la primera ofrenda debía conservar el título de su columna: %+v %v", first.Names, err)
	}

	// Y el nivel de cada una cuenta: la regional a la región, la cuarta al sector, sin mezclarse.
	report, err := db.Report("2026-05")
	if err != nil {
		t.Fatal(err)
	}

	if report.Amount(engine.LevelRegion, string(engine.Temporal1)).Sign() == 0 || report.Amount(engine.LevelSector, string(engine.Temporal4)).Sign() == 0 {
		t.Errorf("cada ofrenda debía ir a su nivel: región %s, sector %s",
			report.Amount(engine.LevelRegion, string(engine.Temporal1)).FloatString(2), report.Amount(engine.LevelSector, string(engine.Temporal4)).FloatString(2))
	}
}

func TestLaDescripcionEscritaAlImportarGanaAlTituloDeLaColumna(t *testing.T) {
	db := openDB(t)

	if _, err := ImportPlantilla(db, PlantillaOptions{File: fourOfferingsFile(t), COP: "5", USD: "500", Convention: "nation", Levels: "1=region,4=sector", Names: map[int]string{1: "Ofrenda de la región"}}); err != nil {
		t.Fatal(err)
	}

	first, err := db.OfferingMatrix(engine.Temporal1, 2026)
	if err != nil || len(first.Names) != 1 || first.Names[0] != "OFRENDA DE LA REGIÓN" {
		t.Fatalf("la descripción escrita debía ganarle al título de la columna: %+v %v", first.Names, err)
	}
}

func TestDescripcionesInvalidasSeRechazan(t *testing.T) {
	db := openDB(t)

	long := strings.Repeat("A", 61)
	if _, err := ImportPlantilla(db, PlantillaOptions{File: fourOfferingsFile(t), COP: "5", USD: "500", Convention: "nation", Levels: "1=region,4=sector", Names: map[int]string{4: long}}); err == nil || !strings.Contains(err.Error(), "ofrenda 4") {
		t.Errorf("un nombre de más de 60 caracteres debía rechazarse indicando la ofrenda: %v", err)
	}

	if _, err := ImportPlantilla(db, PlantillaOptions{File: fourOfferingsFile(t), COP: "5", USD: "500", Convention: "nation", Levels: "1=region,4=sector", Names: map[int]string{5: "Quinta"}}); err == nil {
		t.Error("no hay quinta casilla: debía rechazarse")
	}

	if months, _ := db.Months(); len(months) != 0 {
		t.Errorf("un rechazo no debía dejar nada importado: %d meses", len(months))
	}
}

// templateWith arma una plantilla del mes con dos pastores y los montos dados (celda → monto, en pesos u otra moneda).
func templateWith(t *testing.T, month string, cells map[string]float64) string {
	t.Helper()

	data, err := plantilla.WriteTemplate(plantilla.TemplateOptions{Month: month, Rows: []plantilla.TemplateRow{
		{Church: "A", Code: "C1", Cedula: "10133547", Kind: "Titular", Pastor: "ANA"},
		{Church: "A", Code: "C1", Cedula: "21551267", Kind: "Adjunto", Pastor: "JUAN"},
		{Church: "B", Code: "C2", Cedula: "30111222", Kind: "Titular", Pastor: "LUIS"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	for cell, value := range cells {
		_ = file.SetCellValue("REPORTES", cell, value)
	}

	path := filepath.Join(t.TempDir(), "mes.xlsx")
	if err := file.SaveAs(path); err != nil {
		t.Fatal(err)
	}

	return path
}

// La tarjeta del mes cuenta pastores, no líneas de montos.
func TestLaTarjetaDelMesCuentaPastoresYNoLineasDeMontos(t *testing.T) {
	db := openDB(t)

	// Tres pastores en la lista y cinco líneas de montos (dos pastores con varias ofrendas y monedas).
	path := templateWith(t, "2026-01", map[string]float64{"M3": 100000, "K3": 500, "N3": 2, "M4": 40000, "M5": 70000})
	if _, err := ImportPlantilla(db, PlantillaOptions{File: path, USD: "390.58", COP: "9.41"}); err != nil {
		t.Fatal(err)
	}

	cards, err := MonthCards(db)
	if err != nil || len(cards) != 1 {
		t.Fatalf("debía haber una tarjeta: %v", err)
	}

	if cards[0].Pastors != 3 {
		t.Errorf("la tarjeta debía decir 3 pastores y dice %d", cards[0].Pastors)
	}

	if cards[0].Entries != 5 {
		t.Errorf("las líneas de montos eran 5 y salen %d", cards[0].Entries)
	}
}

// El nivel de la convención solo se pide y se muestra si el mes trae montos de convención.
func TestLaConvencionSoloSePideSiHayMontos(t *testing.T) {
	db := openDB(t)

	// Sin montos de convención y sin nivel: se importa sin pedir nada.
	if _, err := ImportPlantilla(db, PlantillaOptions{File: templateWith(t, "2026-01", map[string]float64{"M3": 100000}), USD: "390.58", COP: "9.41"}); err != nil {
		t.Fatalf("sin convención no debía pedirse su nivel: %v", err)
	}

	// Con montos de convención y sin nivel: se pide, y no se importa nada.
	// La convención es la cuarta ofrenda (columnas T, U y V); sus pesos van en la V.
	withConvention := templateWith(t, "2026-02", map[string]float64{"M3": 100000, "V3": 30000})
	if _, err := ImportPlantilla(db, PlantillaOptions{File: withConvention, USD: "390.58", COP: "9.41"}); err == nil || !strings.Contains(err.Error(), "convención") {
		t.Fatalf("con montos de convención debía pedirse su nivel: %v", err)
	}

	if months, _ := db.Months(); len(months) != 1 {
		t.Errorf("el rechazo no debía dejar el mes importado: %d meses", len(months))
	}

	// Con el nivel elegido se importa y la tarjeta lo marca.
	if _, err := ImportPlantilla(db, PlantillaOptions{File: withConvention, USD: "390.58", COP: "9.41", Convention: "region"}); err != nil {
		t.Fatal(err)
	}

	cards, err := MonthCards(db)
	if err != nil || len(cards) != 2 {
		t.Fatalf("debía haber dos tarjetas: %v", err)
	}

	// del más reciente al más antiguo: febrero (con convención), enero (sin ella)
	if !cards[0].HasConvention || cards[0].Convention != "Región" {
		t.Errorf("febrero tiene convención a la región: %+v", cards[0])
	}

	if cards[1].HasConvention {
		t.Errorf("enero no tiene convención: %+v", cards[1])
	}
}
