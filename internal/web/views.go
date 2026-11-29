package web

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"math/big"
	"net/http"
	"strconv"
	"time"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/store"
)

//go:embed templates
var templateFS embed.FS

// pages son las plantillas de contenido; todas comparten templates/layout.html.
var pages = []string{"acceso", "inicio", "mes", "contabilidad", "asientos", "anular-asiento", "cadena", "envios", "confirmar-envios", "emergencia", "revocar-emergencia", "identidad", "importar", "importar-revisar", "cierre", "fondos", "fondo", "matriz", "unica", "copias", "salir", "salida", "panel", "record", "actualizaciones", "actualizando", "error"}

// templates parseadas una vez al arrancar: cada página con el layout común.
var templates = parseTemplates()

func parseTemplates() map[string]*template.Template {
	funcs := template.FuncMap{
		// ve escribe un monto en formato venezolano: 1.234,56.
		"ve": func(x *big.Rat) string { return engine.FormatVE(x) },
		// monto escribe un monto con su código de moneda visible: 1.234,56 VES; «—» si no hay tasa.
		"monto": func(code string, x *big.Rat) template.HTML {
			if x == nil {
				return "—"
			}

			return template.HTML(template.HTMLEscapeString(engine.FormatVE(x)) + ` <span class="moneda">` + code + `</span>`)
		},
		// pct escribe un porcentaje sin ceros de más: 50, 12.5.
		"pct": app.PercentText,
		// monthRange escribe un rango mensual en letras: octubre a diciembre de 2026.
		"monthRange": app.MonthRangeLabel,
		// dateLabel escribe una fecha de asiento en español.
		"dateLabel": app.DateLabel,
		// accountName usa el catálogo del plan de sector.
		"accountName": app.AccountName,
		"monthLabel":  app.MonthLabel,
		"monthShort":  monthShort,
		"levelLabel":  func(level engine.Level) string { return app.LevelLabel(string(level)) },
		// deductionName es el nombre de una deducción especial: el que le dio la Tesorería Nacional, o el genérico.
		"deductionName": func(name string) string {
			if name == "" {
				return "Deducción especial"
			}

			return name
		},
		"inc":          func(n int) int { return n + 1 },
		"levelSlug":    levelSlug,
		"currencyName": func(currency string) string { return currencyNames[currency] },
		"currencyCode": currencyCode,
		"fieldError":   func(data baseData, field string) string { return data.FieldErrors[field] },
	}

	parsed := make(map[string]*template.Template, len(pages))

	for _, page := range pages {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS,
			"templates/layout.html", "templates/"+page+".html")
		if err != nil {
			panic(fmt.Sprintf("plantilla %s: %v", page, err))
		}

		parsed[page] = t
	}

	return parsed
}

// baseData son los datos que toda página lleva: título, navegación, token CSRF, avisos y versión.
type baseData struct {
	Title       string
	Nav         string
	CSRF        string
	Flashes     []flash
	FieldErrors map[string]string
	Version     string
	Authed      bool
	Identity    *identityView
	Year        int
}

type yearMonths struct {
	Year   string
	Months []app.MonthCard // de enero a diciembre
}

type inicioData struct {
	Base        baseData
	Months      []app.MonthCard
	Years       []yearMonths // el historial agrupado por año, el más reciente primero
	Last        *app.MonthCard
	Latest      string // el mes más reciente, para los accesos del tablero
	LatestLabel string
	Pending     *app.NextMonthView // el mes abierto con el saldo del cierre, esperando sus reportes
}

type mesData struct {
	Base       baseData
	Mes        string
	Label      string
	Section    string
	View       *app.ReportView
	Convention string
}

type contabilidadData struct {
	Base    baseData
	Mes     string
	Label   string
	Section string
	View    *app.AccountingView
}

type asientosData struct {
	Base      baseData
	Mes       string
	Label     string
	Section   string
	FromBook  bool
	Notice    string
	Postings  []store.Posting
	Accounts  []string
	Exchanges []store.Exchange
}

type anularAsientoData struct {
	Base    baseData
	Mes     string
	Label   string
	Section string
	Posting store.Posting
}

type cadenaBreak struct {
	Month, Currency, What string
	Expected, Found       *big.Rat
	Difference            *big.Rat
}

type cadenaData struct {
	Base   baseData
	Months []accounting.Month
	Breaks []cadenaBreak
}

type emergenciaData struct {
	Base    baseData
	Records []store.EmergencyRecord
}

type revocarEmergenciaData struct {
	Base   baseData
	Record store.EmergencyRecord
}

type importarData struct {
	Base  baseData
	Slots []int  // las casillas de ofrenda temporal: 1 a 4
	Mes   string // el mes con que se abre el formulario (AAAA-MM), si viene del cierre del anterior
}

// hiddenField es un campo oculto de un formulario que repite una elección ya hecha.
type hiddenField struct{ Name, Value string }

type importarRevisarData struct {
	Base    baseData
	Label   string
	Preview *app.ImportPreview
	File    string // la plantilla revisada, en base64, para grabarla sin volver a subirla
	Fields  []hiddenField
}

type cierreData struct {
	Base     baseData
	Mes      string
	Label    string
	Section  string
	Book     bool
	Review   *app.CloseReview
	ClosedOn string // cuándo se cerró, en español; vacío si está abierto
}

type fondosData struct {
	Base  baseData
	Cards []fundResumen
}

type fondoData struct {
	Base     baseData
	Fund     store.Fund
	Resumen  fundResumen
	NoMonths bool
}

type accesoData struct {
	Base  baseData
	Error string
}

type errorData struct {
	Base       baseData
	Status     int
	Message    string
	IncidentID string // solo se rellena en errores internos (500)
}

// base arma los datos comunes de una página autenticada.
func (s *Server) base(r *http.Request, title, nav string) baseData {
	sess := sessionOf(r)

	csrf := ""
	if sess != nil {
		csrf = sess.csrf
	}

	return baseData{
		Title: title, Nav: nav, CSRF: csrf, Flashes: s.takeFlashes(r),
		FieldErrors: s.takeFieldErrors(r), Version: s.cfg.Version, Authed: sess != nil, Identity: s.identityOf(), Year: time.Now().Year(),
	}
}

// render dibuja una página dentro del layout.
func (s *Server) render(w http.ResponseWriter, r *http.Request, page string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if err := templates[page].ExecuteTemplate(w, "layout", data); err != nil {
		fmt.Fprintf(s.cfg.Log, "error al renderizar %s: %v\n", page, err)
	}
}

// renderError dibuja la página de error con su estado y un mensaje corto.
// En errores internos (500) nunca revela el detalle al navegador: genera un
// identificador de incidente, lo anota en el registro del servidor junto con el
// detalle original (ruta, error completo) y muestra al usuario solo el mensaje
// genérico con ese identificador, para que el tesorero pueda enviar el log al soporte.
func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, message string) {
	data := errorData{Base: s.base(r, "Error", ""), Status: status, Message: message}

	if status == http.StatusInternalServerError {
		incidentID := newIncidentID()
		data.IncidentID = incidentID
		data.Message = "No se pudo completar la operación. Intente de nuevo y, si se repite, " +
			"envíe el archivo de registro. (Incidente " + incidentID + ")"
		// Registro del incidente con el detalle original para soporte: ruta, error completo.
		fmt.Fprintf(s.cfg.Log, "INCIDENTE %s %s %s: %s\n", incidentID, r.Method, r.URL.Path, message)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)

	if err := templates["error"].ExecuteTemplate(w, "layout", data); err != nil {
		fmt.Fprintf(s.cfg.Log, "error al renderizar error: %v\n", err)
	}
}

// newIncidentID genera un identificador corto y legible para un incidente interno.
func newIncidentID() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "desconocido"
	}

	return hex.EncodeToString(buf)
}

var shortMonths = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}

// monthShort abrevia un mes AAAA-MM: «2026-07» → «jul».
func monthShort(month string) string {
	if len(month) != 7 {
		return month
	}

	number, err := strconv.Atoi(month[5:])
	if err != nil || number < 1 || number > 12 {
		return month
	}

	return shortMonths[number-1]
}
