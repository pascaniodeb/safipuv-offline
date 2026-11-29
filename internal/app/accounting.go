package app

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// BookMonthNotice explica por qué un mes importado del libro es de solo lectura.
const BookMonthNotice = "Este mes viene del libro: es historial y no recibe asientos nuevos"

var veAmount = regexp.MustCompile(`^(?:0|[1-9][0-9]*|[1-9][0-9]{0,2}(?:\.[0-9]{3})+)(?:,[0-9]{1,2})?$`)

// ParseVEAmount lee un monto escrito como lo escribe un usuario venezolano. Vacío es cero;
// no admite signo, separadores ambiguos ni más de dos decimales, y nunca usa float.
func ParseVEAmount(text string) (*big.Rat, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return new(big.Rat), nil
	}
	if !veAmount.MatchString(text) {
		return nil, fmt.Errorf("monto inválido: %q (use, por ejemplo, 1.234,56)", text)
	}

	normalized := strings.ReplaceAll(strings.ReplaceAll(text, ".", ""), ",", ".")
	value, ok := new(big.Rat).SetString(normalized)
	if !ok { // La expresión regular ya lo garantiza; conserva un error seguro ante cambios futuros.
		return nil, fmt.Errorf("monto inválido: %q", text)
	}

	return value, nil
}

// ParseVEBalance lee las tres monedas con ParseVEAmount.
func ParseVEBalance(ves, usd, cop string) (accounting.Balance, error) {
	return parseBalance([]string{ves, usd, cop}, ParseVEAmount)
}

// ParseCLIBalance conserva el formato histórico de la terminal (punto decimal y vacío como cero)
// y también acepta el formato venezolano estricto cuando trae coma decimal.
func ParseCLIBalance(ves, usd, cop string) (accounting.Balance, error) {
	return parseBalance([]string{ves, usd, cop}, parseCLIAmount)
}

func parseCLIAmount(text string) (*big.Rat, error) {
	if strings.Contains(text, ",") {
		return ParseVEAmount(text)
	}

	return engine.ParseAmount(text)
}

func parseBalance(texts []string, parse func(string) (*big.Rat, error)) (accounting.Balance, error) {
	var values [3]*big.Rat
	for i, text := range texts {
		value, err := parse(text)
		if err != nil {
			return accounting.Balance{}, err
		}
		values[i] = value
	}

	return accounting.NewBalance(values[0], values[1], values[2]), nil
}

// DateLabel escribe una fecha de asiento en español sin dejar una fecha ISO a la vista.
func DateLabel(date string) string {
	if date == "" {
		return ""
	}
	parts := strings.Split(date, "-")
	if len(parts) != 3 {
		return date
	}
	year, month, day := parts[0], parts[1], parts[2]
	n, err := strconv.Atoi(month)
	if err != nil || n < 1 || n > 12 {
		return date
	}
	return day + " de " + monthNames[n-1] + " de " + year
}

// AccountName devuelve el nombre legible de una cuenta del plan de sector de v4.
func AccountName(code string) string {
	names := map[string]string{
		"I-100": "Saldo de apertura", "I-101": "Diezmos", "I-102": "Poder del Uno",
		"I-103": "Sede Nacional", "I-104": "Convención", "I-105": "Única Sectorial",
		"I-106": "Campamento de Retiros", "I-107": "Ofrenda especial", "I-108": "Ingresos por inversión",
		"I-109": "ABISOP", "I-110": "Aportes nacionales o extranjeros", "I-111": "Intereses bancarios",
		"I-112": "Otros ingresos", "E-121": "Deducción distrital", "E-122": "Deducción regional",
		"E-123": "Deducción nacional", "E-124": "Envío para ABISOP", "E-125": "Egresos por devoluciones",
		"E-126": "Gestiones y gastos de campamento de retiros", "E-127": "Gestiones y viáticos de directiva sectorial",
		"E-128": "Gestiones y gastos de presbítero sectorial", "E-129": "Gestiones y gastos de secretaría sectorial",
		"E-130": "Gestiones y gastos de tesorería sectorial", "E-131": "Gestiones y gastos de contraloría sectorial",
		"E-132": "Gestiones y viáticos de invitados especiales", "E-133": "Ayudas por construcciones y remodelaciones",
		"E-134": "Ayudas por emergencias médicas y afines", "E-135": "Compra de equipos, maquinaria o bienes muebles",
		"E-136": "Compra de terreno o bienes muebles", "E-137": "Gastos administrativos, papelería, publicaciones y literatura",
		"E-138": "Pago de arriendo, comodato, condominio y afines", "E-139": "Gestiones y gastos por asesoría jurídica y contable",
		"E-140": "Mudanzas y viáticos generales", "E-141": "Entrega del 50% de Única Sectorial",
		"E-142": "Otros egresos no clasificados y extras",
	}
	if name, ok := names[code]; ok {
		return name
	}
	if strings.HasPrefix(code, "E-") {
		return "Egreso " + code
	}
	return "Cuenta " + code
}

// AccountingView es la contabilidad de un mes lista para compartir entre interfaces. En un
// mes del libro solo informa que es historial porque el almacén no reconstruye esa contabilidad.
type AccountingView struct {
	Month     string
	FromBook  bool
	Notice    string
	Statement *store.Result
	Opening   accounting.Balance
	Income    accounting.Balance
	Expense   accounting.Balance
	Exchange  accounting.Balance // efecto de los cambios de divisas; ya está en el cierre
	Closing   accounting.Balance
}

// HasExchange dice si el mes tiene cambios de divisas que mostrar en el resumen.
func (v *AccountingView) HasExchange() bool {
	return v.Statement != nil && (v.Exchange.VES.Sign() != 0 || v.Exchange.USD.Sign() != 0 || v.Exchange.COP.Sign() != 0)
}

// Accounting consulta la contabilidad o devuelve una vista de solo lectura para un mes del libro.
func Accounting(db *store.Store, month string) (*AccountingView, error) {
	overviews, err := db.MonthOverviews()
	if err != nil {
		return nil, err
	}
	for _, overview := range overviews {
		if overview.Month == month && overview.FromBook {
			return &AccountingView{Month: month, FromBook: true, Notice: BookMonthNotice}, nil
		}
	}

	result, err := db.Statement(month)
	if err != nil {
		return nil, err
	}

	return &AccountingView{
		Month: month, Statement: result,
		Opening: result.Opening, Income: result.Income, Expense: result.Expense, Exchange: result.Exchange, Closing: result.Closing,
	}, nil
}

// Statement arma la contabilidad de un mes mediante las reglas únicas del almacén.
func Statement(db *store.Store, month string) (*store.Result, error) {
	return db.Statement(month)
}

// SetOpening fija la apertura mediante las reglas únicas del almacén.
func SetOpening(db *store.Store, month string, balance accounting.Balance) error {
	return db.SetOpening(month, balance)
}

// PostEntry registra un asiento mediante las reglas únicas del almacén.
func PostEntry(db *store.Store, posting store.Posting) (int64, error) {
	return db.PostEntry(posting)
}

// ExchangeRequest es lo que el tesorero escribe para un cambio de divisas: entregó un monto en una moneda y recibió otro
// en otra. Las monedas son ves, usd o cop; los montos se escriben como en Venezuela (1.234,56).
type ExchangeRequest struct {
	Date         string
	FromCurrency string
	FromAmount   string
	ToCurrency   string
	ToAmount     string
	Description  string
}

// RecordExchange registra un cambio de divisas en el mes mediante las reglas únicas del almacén (sin sobregiro).
func RecordExchange(db *store.Store, month string, request ExchangeRequest) (int64, error) {
	from, err := ParseVEAmount(request.FromAmount)
	if err != nil {
		return 0, fmt.Errorf("lo que entregó: %w", err)
	}

	to, err := ParseVEAmount(request.ToAmount)
	if err != nil {
		return 0, fmt.Errorf("lo que recibió: %w", err)
	}

	return db.RecordExchange(store.Exchange{
		Month: month, Date: strings.TrimSpace(request.Date), Description: request.Description,
		FromCurrency: strings.ToLower(request.FromCurrency), From: from,
		ToCurrency: strings.ToLower(request.ToCurrency), To: to,
	})
}

// Unpost anula un asiento manual mediante las reglas únicas del almacén.
func Unpost(db *store.Store, id int64) error {
	return db.Unpost(id)
}

// Suggestions calcula los envíos sin escribirlos.
func Suggestions(db *store.Store, month, currency string) ([]store.Suggestion, error) {
	return db.Suggest(month, currency)
}

// PostSuggestions asienta los envíos con la protección de duplicados del almacén.
func PostSuggestions(db *store.Store, month, currency string) ([]int64, error) {
	return db.PostSuggestions(month, currency)
}

// DeclareEmergency declara una emergencia mediante las reglas únicas del almacén.
func DeclareEmergency(db *store.Store, emergency engine.Emergency, reason string) (int64, error) {
	return db.DeclareEmergency(emergency, reason)
}

// RevokeEmergency revoca una emergencia mediante las reglas únicas del almacén.
func RevokeEmergency(db *store.Store, id int64, reason string) error {
	return db.RevokeEmergency(id, reason)
}

// Emergencies lista el historial completo de emergencias.
func Emergencies(db *store.Store) ([]store.EmergencyRecord, error) {
	return db.Emergencies()
}
