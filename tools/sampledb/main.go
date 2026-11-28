// sampledb crea una base local con datos inventados para revisar todas las pantallas de serve.
package main

import (
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/internal/platform"
	"github.com/pascaniodeb/safipuv-offline/internal/sample"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/plantilla"
	"github.com/pascaniodeb/safipuv-offline/store"
)

func main() {
	out := flag.String("out", "", "ruta de la base demo")
	empty := flag.Bool("empty", false, "crea una base vacía, sin meses (para probar la pantalla de bienvenida)")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "uso: go run ./tools/sampledb -out /tmp/demo.sqlite [-empty]")
		os.Exit(2)
	}

	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fail(err)
	}
	if err := os.Remove(*out); err != nil && !os.IsNotExist(err) {
		fail(err)
	}

	db, err := store.Open(*out)
	if err != nil {
		fail(err)
	}
	defer func() { _ = db.Close() }()

	if *empty {
		fmt.Printf("Base vacía creada: %s\n", *out)
		return
	}

	// Identidad inventada: sin ella el programa solo muestra la pantalla de bienvenida.
	if err := db.SaveIdentity(store.Identity{SectorCode: "capital_centro_1", FirstNames: "TESORERO", LastNames: "DEMO", Nationality: "V", Cedula: "12345678"}); err != nil {
		fail(err)
	}

	book := &legacy.Book{
		Year: 2026,
		Months: []legacy.MonthConfig{
			{Month: "2026-06", USD: "500", COP: "5", ConventionLevel: engine.LevelNation, Temporaries: map[engine.Key]engine.Temporary{}},
		},
		Entries: []legacy.Entry{
			{Month: "2026-06", Church: "TEMPLO DEMO", Pastor: "PASTOR DEMO", Original: "DIEZMOS", Key: engine.Diezmos, Currency: "ves", Amount: "200"},
			{Month: "2026-06", Church: "TEMPLO DEMO", Pastor: "PASTOR DEMO", Original: "UNICA SECTORIAL", Key: engine.UnicaSectorial, Currency: "ves", Amount: "100"},
			{Month: "2026-06", Church: "TEMPLO DEMO", Pastor: "PASTOR DEMO", Original: "ABISOP", Key: engine.Abisop, Currency: "cop", Amount: "50000"},
			{Month: "2026-06", Church: "TEMPLO DEMO", Pastor: "PASTOR DEMO", Original: "CAMPAMENTO DE RETIROS", Key: engine.CampamentoRetiros, Currency: "ves", Amount: "800"},
		},
		Ledger: []legacy.LedgerRow{
			{Month: "2026-06", Kind: "INGRESO", Code: "I-100", V4Codes: []string{"I-100"}, Description: "APERTURA DEMO", VES: "1000", USD: "0", COP: "0", BalVES: "1500", BalUSD: "0", BalCOP: "0"},
			{Month: "2026-06", Kind: "INGRESO", Code: "I-101", V4Codes: []string{"I-101"}, Description: "DIEZMOS DEMO", VES: "200", USD: "0", COP: "0", BalVES: "1500", BalUSD: "0", BalCOP: "0"},
			{Month: "2026-06", Kind: "EGRESO", Code: "E-125", V4Codes: []string{"E-124"}, Description: "Envío a ABISOP DEMO", Reference: "COMP 66", VES: "0", USD: "0", COP: "20000", BalVES: "0", BalUSD: "0", BalCOP: "0"},
		},
	}
	if err := db.ImportBook(book); err != nil {
		fail(err)
	}

	xlsx := filepath.Join(os.TempDir(), "safipuv-offline-demo.xlsx")
	rows := []sample.Row{
		{Church: "TEMPLO NORTE", Code: "DEMO-1", ID: "D-001", Type: "Titular", Pastor: "PASTOR UNO", Amounts: map[int]any{
			sample.Cell(0, 0): 1200, sample.Cell(0, 1): 10, sample.Cell(1, 0): 300, sample.Cell(3, 0): 100,
			sample.Cell(4, 0): 600, sample.Cell(6, 0): 400, sample.Cell(7, 0): 100,
		}},
		{Church: "TEMPLO SUR", Code: "DEMO-2", ID: "D-002", Type: "Titular", Pastor: "PASTOR DOS", Method: "TRANSFERENCIA", Bank: "BANCO DEMO", Reference: "REF-DEMO", PaidOn: "2026-07-15", Amounts: map[int]any{
			sample.Cell(0, 0): 800, sample.Cell(2, 0): 250, sample.Cell(4, 0): 50, sample.Cell(5, 0): 350, sample.Cell(7, 0): 125,
		}},
		{Church: "TEMPLO ESTE", Code: "DEMO-3", ID: "D-003", Type: "Adjunto", Pastor: "PASTOR TRES", Amounts: map[int]any{
			sample.Cell(0, 0): 600, sample.Cell(5, 1): 5, sample.Cell(6, 2): 200,
		}},
	}
	if err := sample.WriteFile(xlsx, sample.Options{
		Month: "2026-07", Rates: "500 Bs por dólar y 5 pesos por bolívar",
		GroupNames: map[int]string{7: "EVANGELISMO SECTORIAL"},
	}, rows); err != nil {
		fail(err)
	}
	defer func() { _ = os.Remove(xlsx) }()

	sheet, err := plantilla.Read(xlsx)
	if err != nil {
		fail(err)
	}
	if err := db.ImportPlantilla(sheet, store.MonthSettings{
		Month: "2026-07", USD: "500", COP: "5", ConventionLevel: engine.LevelRegion,
		TemporaryLevels: map[engine.Key]engine.Level{engine.Temporal1: engine.LevelSector},
	}); err != nil {
		fail(err)
	}

	if err := app.SetOpening(db, "2026-07", accountingBalance("2500", "20", "1000")); err != nil {
		fail(err)
	}
	if _, err := app.PostEntry(db, store.Posting{Month: "2026-07", Date: "2026-07-20", Code: "E-121", Concept: "ENVÍO DEMO YA PAGADO", Reference: "DEMO-ENVIO", Amount: accountingBalance("100", "0", "0")}); err != nil {
		fail(err)
	}

	// Los fondos: aperturas conocidas en el primer mes y salidas asentadas en el segundo, para
	// revisar las tarjetas de fondos, su estado mes a mes y las descargas.
	fundOpenings := []struct {
		fund    string
		balance accounting.Balance
	}{
		{"abisop", accountingBalance("0", "0", "20000")},
		{"campamento", accountingBalance("1500", "0", "0")},
		{"unica", accountingBalance("3000", "0", "0")},
	}
	for _, opening := range fundOpenings {
		if err := app.SetFundOpening(db, opening.fund, "2026-06", opening.balance); err != nil {
			fail(err)
		}
	}

	fundExits := []store.Posting{
		{Month: "2026-07", Date: "2026-07-12", Code: "E-124", Concept: "Envío a ABISOP DEMO", Reference: "COMP 71", Amount: accountingBalance("0", "0", "10000")},
		{Month: "2026-07", Date: "2026-07-14", Code: "E-126", Concept: "Gastos de campamento DEMO", Reference: "COMP 72", Amount: accountingBalance("900", "0", "0")},
		{Month: "2026-07", Date: "2026-07-15", Code: "E-141", Concept: "Entrega de prueba de la Única DEMO", Reference: "ACTA 7", Amount: accountingBalance("200", "0", "0")},
	}
	for _, posting := range fundExits {
		if _, err := app.PostEntry(db, posting); err != nil {
			fail(err)
		}
	}

	if _, err := db.DeclareEmergency(engine.Emergency{
		From: "2026-06", To: "2026-06", Percent: big.NewRat(25, 1), Levels: []engine.Level{engine.LevelSector},
	}, "EMERGENCIA DEMO REVOCADA PARA PRUEBAS"); err != nil {
		fail(err)
	}
	if err := db.RevokeEmergency(1, "SE REVOCA SOLO PARA CUBRIR EL ESTADO DEMO"); err != nil {
		fail(err)
	}
	if _, err := db.DeclareEmergency(engine.Emergency{
		From: "2026-07", To: "2026-09", Percent: big.NewRat(50, 1), Levels: []engine.Level{engine.LevelSector, engine.LevelDistrict, engine.LevelRegion}, Name: "Emergencia económica",
	}, "EMERGENCIA DEMO VIGENTE PARA REVISAR ENVIOS"); err != nil {
		fail(err)
	}

	// Algunas copias de seguridad para que la pantalla /copias tenga qué mostrar.
	if err := crearCopiasDemo(db); err != nil {
		fail(err)
	}

	fmt.Printf("Base demo creada: %s\n", *out)
}

// crearCopiasDemo guarda un par de copias de seguridad de la base demo en la carpeta de datos
// de SAFIPUV, para que la pantalla /copias tenga qué mostrar al auditarla.
func crearCopiasDemo(db *store.Store) error {
	copiasDir, err := platform.CopiesDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(copiasDir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(copiasDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "datos-") && strings.HasSuffix(e.Name(), ".sqlite") {
			_ = os.Remove(filepath.Join(copiasDir, e.Name()))
		}
	}
	hora := time.Now().Format("20060102-150405")
	for i := 0; i < 3; i++ {
		dest := filepath.Join(copiasDir, fmt.Sprintf("datos-%s-%d.sqlite", hora, i))
		if err := db.BackupInto(dest); err != nil {
			return err
		}
	}
	return nil
}

func accountingBalance(ves, usd, cop string) accounting.Balance {
	return accounting.NewBalance(mustRat(ves), mustRat(usd), mustRat(cop))
}

func mustRat(value string) *big.Rat {
	result, ok := new(big.Rat).SetString(value)
	if !ok {
		fail(fmt.Errorf("monto demo inválido: %s", value))
	}
	return result
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
