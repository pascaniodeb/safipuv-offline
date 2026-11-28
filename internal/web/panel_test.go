package web

import (
	"math"
	"math/big"
	"net/http"
	"strings"
	"testing"

	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// panelDB es la base de prueba con contabilidad en 2026-11: saldo de apertura y un egreso asentado.
func panelDB(t *testing.T) *store.Store {
	t.Helper()

	db := seedDB(t)

	opening, err := app.ParseVEBalance("10.000,00", "100,00", "")
	if err != nil {
		t.Fatal(err)
	}

	if err := app.SetOpening(db, "2026-11", opening); err != nil {
		t.Fatal(err)
	}

	amount, err := app.ParseVEBalance("1.500,00", "20,00", "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := app.PostEntry(db, store.Posting{Month: "2026-11", Code: "E-121", Concept: "Pago de prueba", Amount: amount}); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestPanelMuestraIngresosEgresosSaldoYLosMesesMayores(t *testing.T) {
	db := panelDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)

	anon := get(t, client, ts.URL+"/panel")
	_ = anon.Body.Close()

	if anon.StatusCode != http.StatusSeeOther || anon.Header.Get("Location") != "/acceso" {
		t.Fatalf("sin sesión debía pedir entrar: %d", anon.StatusCode)
	}

	login(t, client, ts)

	page := body(t, get(t, client, ts.URL+"/panel"))
	for _, want := range []string{"Panel", "Ingresos", "Egresos", "Saldo actual", "Mayor ingreso", "Mayor egreso", "Ingresos y egresos por mes", "Saldo al cierre de cada mes", `<svg class="grafica"`, `class="barra-ingreso"`, `class="barra-egreso"`, "Datos de los gráficos", "/panel?moneda=usd", "VES"} {
		if !strings.Contains(page, want) {
			t.Errorf("el panel debía contener %q", want)
		}
	}

	// Un texto raro en la moneda cae a bolívares; las otras monedas se eligen por su código.
	for query, want := range map[string]string{"?moneda=usd": "USD", "?moneda=cop": "COP", "?moneda=eur": "VES", "?moneda=%3Cscript%3E": "VES"} {
		page := body(t, get(t, client, ts.URL+"/panel"+query))
		if !strings.Contains(page, want) || strings.Contains(page, "<script>alert") {
			t.Errorf("%s debía mostrarse en %s", query, want)
		}
	}
}

func TestPanelCalculaConLosMismosNumerosQueLaContabilidad(t *testing.T) {
	db := panelDB(t)

	view, err := app.Dashboard(db, "ves")
	if err != nil || len(view.Months) == 0 {
		t.Fatalf("debía haber meses: %v", err)
	}

	for _, month := range view.Months {
		result, err := db.Statement(month.Month)
		if month.FromBook || err != nil {
			continue // los meses del libro salen de la cadena
		}

		if month.Income.Cmp(result.Income.VES) != 0 || month.Expense.Cmp(result.Expense.VES) != 0 || month.Closing.Cmp(result.Closing.VES) != 0 {
			t.Errorf("%s: el panel no coincide con la contabilidad", month.Month)
		}
	}

	if view.BestIncome == nil || view.BestExpense == nil {
		t.Fatal("debían calcularse los meses de mayor ingreso y egreso")
	}

	for _, month := range view.Months {
		if month.Income.Cmp(view.BestIncome.Income) > 0 || month.Expense.Cmp(view.BestExpense.Expense) > 0 {
			t.Errorf("%s supera al mes que se dijo mayor", month.Month)
		}
	}

	// Meses en orden cronológico.
	for i := 1; i < len(view.Months); i++ {
		if view.Months[i-1].Month >= view.Months[i].Month {
			t.Errorf("los meses debían ir del más antiguo al más reciente: %s, %s", view.Months[i-1].Month, view.Months[i].Month)
		}
	}
}

func TestLasGraficasNoSalenDelDibujoYElSaldoNegativoVaEnRojo(t *testing.T) {
	view := &app.DashboardView{Currency: "ves", Months: []app.DashboardMonth{
		{Month: "2026-01", Label: "enero de 2026", Income: ratOf(1000), Expense: ratOf(400), Closing: ratOf(600)},
		{Month: "2026-02", Label: "febrero de 2026", Income: ratOf(200), Expense: ratOf(900), Closing: ratOf(-100)},
	}}

	for _, c := range []chart{incomeExpenseChart(view), closingChart(view)} {
		if len(c.Rects) == 0 {
			t.Fatalf("%s no dibujó barras", c.Title)
		}

		for _, rect := range c.Rects {
			if rect.X < 0 || rect.Y < 0 || rect.H < 0 || rect.X+rect.W > c.Width || rect.Y+rect.H > c.Height || math.IsNaN(rect.X+rect.Y+rect.W+rect.H) {
				t.Errorf("%s: una barra se sale del dibujo: %+v", c.Title, rect)
			}
		}
	}

	closing := closingChart(view)

	var negative bool

	for _, rect := range closing.Rects {
		if rect.Class == "barra-negativa" {
			negative = true
		}
	}

	if !negative {
		t.Error("el saldo negativo debía dibujarse con la clase barra-negativa")
	}
}

func TestCompactoDelEje(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 820: "820", 350000: "350 mil", 1500000: "1,5 M", -2500000: "−2,5 M"} {
		if got := compact(in); got != want {
			t.Errorf("compact(%v) = %q, quería %q", in, got, want)
		}
	}
}

func ratOf(n int64) *big.Rat { return big.NewRat(n, 1) }

// La pantalla del reporte muestra lo recibido en cada divisa (sin convertir) y las tasas, además de lo convertido.
func TestElReporteMuestraLoRecibidoEnCadaDivisaYLasTasas(t *testing.T) {
	db := seedDB(t)
	_, ts := newServer(t, db)
	client := newClient(t)
	login(t, client, ts)

	lines, total, err := db.Received("2026-11")
	if err != nil || len(lines) == 0 {
		t.Fatalf("seedDB debía tener entregas en 2026-11: %v", err)
	}

	page := body(t, get(t, client, ts.URL+"/meses/2026-11"))
	for _, want := range []string{"Lo recibido en cada divisa", "sin convertir", "Total recibido", "Ofrendas convertidas", "Tasas del mes:", "Bs por dólar", "pesos por bolívar"} {
		if !strings.Contains(page, want) {
			t.Errorf("el reporte debía contener %q", want)
		}
	}

	// Cada total recibido aparece tal cual, en el formato de la pantalla.
	for _, value := range []*big.Rat{total.VES, total.USD, total.COP} {
		if value.Sign() != 0 && !strings.Contains(page, engine.FormatVE(value)) {
			t.Errorf("faltó el total recibido %s en la pantalla", engine.FormatVE(value))
		}
	}
}
