package web

import (
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

var monthShape = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// parseWebBalance valida cada moneda por separado para mostrar el error junto al campo
// correcto. La conversión sigue siendo exacta y usa big.Rat dentro de internal/app.
func parseWebBalance(values map[string]string) (accounting.Balance, map[string]string) {
	amounts := map[string]*big.Rat{}
	fieldErrors := make(map[string]string)
	labels := map[string]string{"ves": "bolívares", "usd": "dólares", "cop": "pesos"}

	for _, field := range []string{"ves", "usd", "cop"} {
		value, err := app.ParseVEAmount(values[field])
		if err != nil {
			fieldErrors[field] = fmt.Sprintf("El monto en %s no es válido. Escriba, por ejemplo, 1.234,56.", labels[field])
			continue
		}
		amounts[field] = value
	}

	return accounting.NewBalance(amounts["ves"], amounts["usd"], amounts["cop"]), fieldErrors
}

func amountFieldErrors(text string) map[string]string {
	message := "Indique al menos un monto válido. Escriba, por ejemplo, 1.234,56."
	if strings.Contains(text, "más de dos decimales") {
		message = "El monto no puede tener más de dos decimales. Escriba, por ejemplo, 1.234,56."
	}
	return map[string]string{"ves": message, "usd": message, "cop": message}
}

func postingFieldErrors(err error) map[string]string {
	text := err.Error()
	switch {
	case strings.Contains(text, "fecha"):
		return map[string]string{"fecha": "La fecha no es válida para este mes. Use, por ejemplo, 15/07/2026."}
	case strings.Contains(text, "cuenta"):
		return map[string]string{"cuenta": "Elija una cuenta del plan de cuentas, por ejemplo, E-121."}
	case strings.Contains(text, "montos negativos"), strings.Contains(text, "ningún monto"), strings.Contains(text, "más de dos decimales"):
		return amountFieldErrors(text)
	default:
		return nil
	}
}

func emergencyInputErrors(from, to, percentText, reason string, levels []engine.Level) map[string]string {
	result := make(map[string]string)
	if !monthShape.MatchString(from) {
		result["desde"] = "Escriba un mes válido, por ejemplo, julio de 2026."
	}
	if !monthShape.MatchString(to) {
		result["hasta"] = "Escriba un mes válido, por ejemplo, julio de 2026."
	}
	if monthShape.MatchString(from) && monthShape.MatchString(to) && from > to {
		result["hasta"] = "El mes final no puede ser anterior al inicial. Elija, por ejemplo, agosto de 2026."
	}
	percent, ok := new(big.Rat).SetString(percentText)
	if !ok || percent.Sign() <= 0 || percent.Cmp(big.NewRat(100, 1)) > 0 {
		result["porcentaje"] = "El porcentaje debe ser mayor que 0 y no pasar de 100. Escriba, por ejemplo, 50."
	}
	if len(levels) == 0 {
		result["niveles"] = "Seleccione al menos un nivel: sector, distrito o región."
	}
	count := utf8.RuneCountInString(strings.Join(strings.Fields(reason), " "))
	if count < 10 || count > 255 {
		result["motivo"] = "El motivo debe tener entre 10 y 255 caracteres. Escriba, por ejemplo, Ajuste del aporte mensual."
	}
	return result
}

func emergencyFieldErrors(err error) map[string]string {
	text := err.Error()
	switch {
	case strings.Contains(text, "porcentaje"):
		return map[string]string{"porcentaje": "El porcentaje debe ser mayor que 0 y no pasar de 100. Escriba, por ejemplo, 50."}
	case strings.Contains(text, "meses de la deducción especial"):
		return map[string]string{"desde": "Escriba un mes válido, por ejemplo, julio de 2026.", "hasta": "Escriba un mes válido, por ejemplo, julio de 2026."}
	case strings.Contains(text, "mes de fin"):
		return map[string]string{"hasta": "El mes final no puede ser anterior al inicial. Elija, por ejemplo, agosto de 2026."}
	case strings.Contains(text, "niveles") || strings.Contains(text, "nivel "):
		return map[string]string{"niveles": "Seleccione al menos un nivel: sector, distrito o región."}
	case strings.Contains(text, "motivo"):
		return map[string]string{"motivo": "El motivo debe tener entre 10 y 255 caracteres. Escriba, por ejemplo, Ajuste del aporte mensual."}
	case strings.Contains(text, "solapa"):
		return map[string]string{"desde": "El período se solapa con otra deducción especial vigente. Elija otro período.", "hasta": "El período se solapa con otra deducción especial vigente. Elija otro período."}
	default:
		return nil
	}
}

func importFieldErrors(err error) map[string]string {
	text := strings.ToLower(err.Error())
	result := make(map[string]string)
	fields := map[string][]string{
		"archivo": {"archivo", "plantilla"}, "mes": {"mes", "aaaa-mm"}, "usd": {"dólar", "usd", "tasa"},
		"cop": {"peso", "cop", "tasa"}, "convencion": {"convención", "convencion"},
	}
	if slot := slotInMessage(text); slot > 0 {
		result[fmt.Sprintf("nombre%d", slot)] = "Use un nombre más corto: hasta 60 caracteres."
	}
	for field, words := range fields {
		for _, word := range words {
			if strings.Contains(text, word) {
				result[field] = "Revise este campo y use el formato indicado."
				break
			}
		}
	}
	return result
}

// slotInMessage saca el número de casilla de «el nombre de la ofrenda 4 no puede pasar de…»; 0 si no es ese error.
func slotInMessage(text string) int {
	var slot int
	if _, err := fmt.Sscanf(text, "el nombre de la ofrenda %d no puede pasar", &slot); err == nil {
		return slot
	}

	return 0
}

// handleNotFound responde 404 a cualquier ruta que no existe.
func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusNotFound, "Esa página no existe.")
}

// handleInicio muestra la pantalla de inicio con los meses guardados.
func (s *Server) handleInicio(w http.ResponseWriter, r *http.Request) {
	cards, err := app.MonthCards(s.cfg.Store)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data := inicioData{Base: s.base(r, "Inicio", "inicio"), Months: cards}
	if data.Pending, err = app.PendingOpening(s.cfg.Store); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}
	if len(cards) > 0 {
		data.Latest, data.LatestLabel = cards[0].Month, cards[0].Label
		data.Last = &cards[0]
		data.Years = groupByYear(cards)
	}

	s.render(w, r, "inicio", data)
}

// groupByYear agrupa los meses (del más reciente al más antiguo) por año, el más reciente primero, y dentro de cada
// año de enero a diciembre: el historial del inicio.
func groupByYear(cards []app.MonthCard) []yearMonths {
	var years []yearMonths

	for _, card := range cards {
		year := card.Month[:4]
		if len(years) == 0 || years[len(years)-1].Year != year {
			years = append(years, yearMonths{Year: year})
		}

		last := &years[len(years)-1]
		last.Months = append([]app.MonthCard{card}, last.Months...)
	}

	return years
}

// handleMes muestra el reporte de un mes, con el mismo cálculo del comando report.
func (s *Server) handleMes(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")

		return
	}

	view, err := app.Report(s.cfg.Store, mes)
	if err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")

			return
		}

		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	s.render(w, r, "mes", mesData{
		Base:       s.base(r, app.MonthLabel(mes), ""),
		Mes:        mes,
		Label:      app.MonthLabel(mes),
		Section:    "reporte",
		View:       view,
		Convention: string(view.Convention),
	})
}

// handleCadena muestra los saldos que el libro declaró y resalta cada ruptura encontrada.
func (s *Server) handleCadena(w http.ResponseWriter, r *http.Request) {
	rows, err := s.cfg.Store.Ledger()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}

	months, breaks := accounting.Chain(rows)
	data := cadenaData{Base: s.base(r, "Cadena de saldos", "cadena"), Months: months}
	for _, item := range breaks {
		difference := new(big.Rat).Sub(item.Expected, item.Found)
		if difference.Sign() < 0 {
			difference.Neg(difference)
		}
		data.Breaks = append(data.Breaks, cadenaBreak{
			Month: app.MonthLabel(item.Month), Currency: currencyTag(strings.ToLower(item.Currency)), What: item.What,
			Expected: item.Expected, Found: item.Found, Difference: difference,
		})
	}

	s.render(w, r, "cadena", data)
}

// handleEmergencia muestra el historial completo y el formulario de declaración.
func (s *Server) handleEmergencia(w http.ResponseWriter, r *http.Request) {
	records, err := s.cfg.Store.Emergencies()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}

	s.render(w, r, "emergencia", emergenciaData{
		Base: s.base(r, "Deducción especial", "deduccion"), Records: records,
	})
}

// handleEmergenciaPost declara una emergencia mediante la misma validación del dominio y vuelve por PRG.
func (s *Server) handleEmergenciaPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	percentText := strings.TrimSpace(r.PostFormValue("porcentaje"))
	percent, _ := new(big.Rat).SetString(percentText)
	if percent == nil {
		percent = new(big.Rat)
	}

	emergency := engine.Emergency{
		From: strings.TrimSpace(r.PostFormValue("desde")),
		To:   strings.TrimSpace(r.PostFormValue("hasta")), Percent: percent,
		Name: r.PostFormValue("nombre"),
	}
	for _, field := range []struct {
		name  string
		level engine.Level
	}{
		{name: "nivel_sector", level: engine.LevelSector},
		{name: "nivel_distrito", level: engine.LevelDistrict},
		{name: "nivel_region", level: engine.LevelRegion},
	} {
		if r.PostFormValue(field.name) != "" {
			emergency.Levels = append(emergency.Levels, field.level)
		}
	}

	inputErrors := emergencyInputErrors(emergency.From, emergency.To, percentText, r.PostFormValue("motivo"), emergency.Levels)
	if len(inputErrors) > 0 {
		message := "Revise los campos indicados."
		if len(inputErrors) == 1 && percent.Sign() <= 0 {
			message = "el porcentaje de la deducción especial debe ser mayor que 0 y no pasar de 100"
		}
		s.addFlash(r, "error", message)
		s.addFieldErrors(r, inputErrors)
		http.Redirect(w, r, "/deduccion-especial", http.StatusSeeOther)
		return
	}

	id, err := s.cfg.Store.DeclareEmergency(emergency, r.PostFormValue("motivo"))
	if err != nil {
		s.addFlash(r, "error", err.Error())
		s.addFieldErrors(r, emergencyFieldErrors(err))
		http.Redirect(w, r, "/deduccion-especial", http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", fmt.Sprintf("Deducción especial declarada: número %d.", id))
	http.Redirect(w, r, "/deduccion-especial", http.StatusSeeOther)
}

// emergencyRecord devuelve solo una emergencia vigente; las revocadas ya son historia.
func (s *Server) emergencyRecord(textID string) (store.EmergencyRecord, bool, error) {
	id, err := strconv.ParseInt(textID, 10, 64)
	if err != nil || id <= 0 {
		return store.EmergencyRecord{}, false, nil
	}

	records, err := s.cfg.Store.Emergencies()
	if err != nil {
		return store.EmergencyRecord{}, false, err
	}
	for _, record := range records {
		if record.ID == id && !record.Revoked {
			return record, true, nil
		}
	}
	return store.EmergencyRecord{}, false, nil
}

// handleRevocarEmergencia muestra una confirmación separada; el GET nunca modifica datos.
func (s *Server) handleRevocarEmergencia(w http.ResponseWriter, r *http.Request) {
	record, ok, err := s.emergencyRecord(r.PathValue("id"))
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Esa deducción especial no está vigente.")
		return
	}

	s.render(w, r, "revocar-emergencia", revocarEmergenciaData{
		Base: s.base(r, "Confirmar revocación", "deduccion"), Record: record,
	})
}

// handleRevocarEmergenciaPost exige motivo, revoca por POST y vuelve por PRG.
func (s *Server) handleRevocarEmergenciaPost(w http.ResponseWriter, r *http.Request) {
	record, ok, err := s.emergencyRecord(r.PathValue("id"))
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Esa deducción especial no está vigente.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	if err := s.cfg.Store.RevokeEmergency(record.ID, r.PostFormValue("motivo")); err != nil {
		s.addFlash(r, "error", err.Error())
		s.addFieldErrors(r, map[string]string{"motivo": "El motivo debe tener entre 10 y 255 caracteres. Escriba, por ejemplo, Ajuste del aporte mensual."})
		http.Redirect(w, r, fmt.Sprintf("/deduccion-especial/%d/revocar", record.ID), http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", fmt.Sprintf("Deducción especial revocada: número %d.", record.ID))
	http.Redirect(w, r, "/deduccion-especial", http.StatusSeeOther)
}

// handleContabilidad muestra la apertura, los movimientos por cuenta y el cierre del mes.
func (s *Server) handleContabilidad(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")
		return
	}

	overview, exists, overviewErr := s.monthOverview(mes)
	if overviewErr != nil {
		s.renderError(w, r, http.StatusInternalServerError, overviewErr.Error())
		return
	}
	if !exists {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
		return
	}

	var view *app.AccountingView
	var err error
	if overview.FromBook {
		view, err = app.Accounting(s.cfg.Store, mes)
	} else {
		view, err = app.Accounting(s.cfg.Store, mes)
		if errors.Is(err, store.ErrNoOpening) || errors.Is(err, store.ErrBookMonth) {
			// Un mes sin apertura muestra solo el formulario para fijarla. Si la apertura
			// anterior es un historial sin saldo declarado, el almacén devuelve ErrBookMonth.
			view = &app.AccountingView{Month: mes}
			err = nil
		}
	}
	if err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
			return
		}
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}

	s.render(w, r, "contabilidad", contabilidadData{
		Base: s.base(r, "Contabilidad de "+app.MonthLabel(mes), ""), Mes: mes,
		Label: app.MonthLabel(mes), Section: "contabilidad", View: view,
	})
}

// handleApertura fija el saldo inicial con montos venezolanos exactos y vuelve por PRG.
func (s *Server) handleApertura(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	balance, fieldErrors := parseWebBalance(map[string]string{"ves": r.PostFormValue("ves"), "usd": r.PostFormValue("usd"), "cop": r.PostFormValue("cop")})
	var err error
	if len(fieldErrors) > 0 {
		err = errors.New("monto inválido: revise los montos indicados")
	}
	if err == nil {
		err = app.SetOpening(s.cfg.Store, mes, balance)
	}
	if err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
			return
		}
		s.addFlash(r, "error", err.Error())
		s.addFieldErrors(r, fieldErrors)
		http.Redirect(w, r, "/meses/"+mes+"/contabilidad", http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", "Apertura guardada.")
	http.Redirect(w, r, "/meses/"+mes+"/contabilidad", http.StatusSeeOther)
}

// handleAsientos lista los asientos manuales y, salvo en meses del libro, muestra el formulario.
func (s *Server) handleAsientos(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	overview, ok, err := s.monthOverview(mes)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
		return
	}

	data := asientosData{
		Base: s.base(r, "Asientos de "+app.MonthLabel(mes), ""), Mes: mes,
		Label: app.MonthLabel(mes), Section: "asientos", FromBook: overview.FromBook,
	}
	if overview.FromBook {
		data.Notice = app.BookMonthNotice
	} else {
		data.Postings, err = s.cfg.Store.Postings(mes)
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		data.Exchanges, err = s.cfg.Store.Exchanges(mes)
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		for _, code := range legacy.V4SectorCodes() {
			if code != "I-100" {
				data.Accounts = append(data.Accounts, code)
			}
		}
	}

	s.render(w, r, "asientos", data)
}

// handleAsientoPost registra un asiento; las reglas de cuenta, mes y fecha viven en el almacén.
func (s *Server) handleAsientoPost(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	amount, fieldErrors := parseWebBalance(map[string]string{"ves": r.PostFormValue("ves"), "usd": r.PostFormValue("usd"), "cop": r.PostFormValue("cop")})
	var err error
	if len(fieldErrors) > 0 {
		err = errors.New("monto inválido: revise los montos indicados")
	}
	var id int64
	if err == nil {
		id, err = app.PostEntry(s.cfg.Store, store.Posting{
			Month: mes, Date: r.PostFormValue("fecha"), Code: r.PostFormValue("cuenta"),
			Concept: r.PostFormValue("concepto"), Reference: r.PostFormValue("referencia"), Amount: amount,
		})
	}
	if err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
			return
		}
		s.addFlash(r, "error", err.Error())
		if len(fieldErrors) == 0 {
			fieldErrors = postingFieldErrors(err)
		}
		s.addFieldErrors(r, fieldErrors)
		http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", fmt.Sprintf("Asiento registrado: número %d.", id))
	http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
}

// handleAnularAsiento muestra una confirmación separada; el GET nunca modifica datos.
func (s *Server) handleAnularAsiento(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	posting, ok, err := s.postingInMonth(mes, r.PathValue("id"))
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Ese asiento no existe en este mes.")
		return
	}

	s.render(w, r, "anular-asiento", anularAsientoData{
		Base: s.base(r, "Confirmar anulación", ""), Mes: mes, Label: app.MonthLabel(mes),
		Section: "asientos", Posting: posting,
	})
}

// handleAnularAsientoPost comprueba de nuevo la pertenencia al mes y anula por POST + PRG.
func (s *Server) handleAnularAsientoPost(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	posting, ok, err := s.postingInMonth(mes, r.PathValue("id"))
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Ese asiento no existe en este mes.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}
	if err := app.Unpost(s.cfg.Store, posting.ID); err != nil {
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", fmt.Sprintf("Asiento anulado: número %d.", posting.ID))
	http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
}

func (s *Server) monthOverview(month string) (store.MonthOverview, bool, error) {
	if !monthShape.MatchString(month) {
		return store.MonthOverview{}, false, nil
	}
	overviews, err := s.cfg.Store.MonthOverviews()
	if err != nil {
		return store.MonthOverview{}, false, err
	}
	for _, overview := range overviews {
		if overview.Month == month {
			return overview, true, nil
		}
	}
	return store.MonthOverview{}, false, nil
}

func (s *Server) postingInMonth(month, textID string) (store.Posting, bool, error) {
	if !monthShape.MatchString(month) {
		return store.Posting{}, false, nil
	}
	id, err := strconv.ParseInt(textID, 10, 64)
	if err != nil || id <= 0 {
		return store.Posting{}, false, nil
	}
	postings, err := s.cfg.Store.Postings(month)
	if err != nil {
		return store.Posting{}, false, err
	}
	for _, posting := range postings {
		if posting.ID == id {
			return posting, true, nil
		}
	}
	return store.Posting{}, false, nil
}

// handleConvencion fija el nivel de la convención de un mes (solo POST).
func (s *Server) handleConvencion(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")

		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)

		return
	}

	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	convention := r.PostFormValue("convencion")

	if err := app.SetConvention(s.cfg.Store, mes, convention); err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")

			return
		}

		s.addFlash(r, "error", err.Error())
		s.addFieldErrors(r, map[string]string{"convencion": "Elija distrito, región o nacional. Escriba, por ejemplo, región."})
		http.Redirect(w, r, "/meses/"+mes, http.StatusSeeOther)

		return
	}

	s.addFlash(r, "ok", fmt.Sprintf("La convención de %s va a %s.", app.MonthLabel(mes), app.LevelLabel(convention)))
	http.Redirect(w, r, "/meses/"+mes, http.StatusSeeOther)
}

// handleImportar muestra el formulario para subir la plantilla de v4.
func (s *Server) handleImportar(w http.ResponseWriter, r *http.Request) {
	month := r.URL.Query().Get("mes")
	if !monthShape.MatchString(month) {
		month = ""
	}

	s.render(w, r, "importar", importarData{Base: s.base(r, "Importar un mes", "importar"), Slots: []int{1, 2, 3, 4}, Mes: month})
}

// handleImportarPost recibe la plantilla .xlsx y guarda el mes. Es todo o nada: un error de
// datos rechaza el lote entero con un mensaje que nombra la fila. El archivo se copia a un
// temporal que siempre se borra.
func (s *Server) handleImportarPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.renderError(w, r, http.StatusRequestEntityTooLarge, "El archivo supera el máximo permitido (20 MB).")

			return
		}

		s.addFlash(r, "error", "No se pudo leer el archivo enviado.")
		s.addFieldErrors(r, map[string]string{"archivo": "Elija un archivo .xlsx de la plantilla de importación."})
		http.Redirect(w, r, "/importar", http.StatusSeeOther)

		return
	}

	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	file, header, err := r.FormFile("archivo")
	if err != nil {
		s.addFlash(r, "error", "Elija el archivo .xlsx de la plantilla de reportes.")
		s.addFieldErrors(r, map[string]string{"archivo": "Elija un archivo .xlsx de la plantilla de importación."})
		http.Redirect(w, r, "/importar", http.StatusSeeOther)

		return
	}

	defer func() { _ = file.Close() }()

	if !strings.HasSuffix(strings.ToLower(header.Filename), ".xlsx") {
		s.addFlash(r, "error", "Solo se aceptan archivos .xlsx de la plantilla de reportes.")
		s.addFieldErrors(r, map[string]string{"archivo": "El archivo debe terminar en .xlsx. Por ejemplo, reportes-julio.xlsx."})
		http.Redirect(w, r, "/importar", http.StatusSeeOther)

		return
	}

	tmp, err := os.CreateTemp("", "safipuv-import-*.xlsx")
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo crear el archivo temporal.")

		return
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	content, err := io.ReadAll(io.TeeReader(file, tmp))
	if err != nil {
		_ = tmp.Close()
		s.addFlash(r, "error", "No se pudo copiar el archivo enviado.")
		http.Redirect(w, r, "/importar", http.StatusSeeOther)

		return
	}

	if err := tmp.Close(); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo cerrar el archivo temporal.")

		return
	}

	options := importOptions(r, tmp.Name())

	// Nada se guarda todavía: se lee la plantilla, se valida y se muestra lo que dirá la importación.
	preview, err := app.PreviewPlantilla(s.cfg.Store, options)
	if err != nil {
		s.addFlash(r, "error", err.Error())
		s.addFieldErrors(r, importFieldErrors(err))
		http.Redirect(w, r, "/importar", http.StatusSeeOther)

		return
	}

	s.render(w, r, "importar-revisar", importarRevisarData{
		Base: s.base(r, "Revisar antes de guardar", "importar"), Label: app.MonthLabel(preview.Month), Preview: preview,
		File: base64.StdEncoding.EncodeToString(content), Fields: importHiddenFields(r),
	})
}

// handleImportarConfirmar guarda el mes que el tesorero acaba de revisar. El archivo vuelve en la propia página de
// revisión y se valida otra vez entero: lo guardado es exactamente lo que se leyó, no lo que diga el navegador.
func (s *Server) handleImportarConfirmar(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "No se pudo leer lo enviado: suba la plantilla de nuevo.", http.StatusBadRequest)

		return
	}

	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	content, err := base64.StdEncoding.DecodeString(r.FormValue("archivo64"))
	if err != nil || len(content) == 0 {
		s.addFlash(r, "error", "No se pudo recuperar la plantilla revisada: súbala de nuevo.")
		http.Redirect(w, r, "/importar", http.StatusSeeOther)

		return
	}

	// Copia de seguridad antes de importar: si algo sale mal, el tesorero puede restaurar.
	if _, err := crearCopiaDeSeguridad(s.cfg.Store, s.copiesDir); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo hacer la copia de seguridad antes de importar.")

		return
	}

	tmp, err := os.CreateTemp("", "safipuv-import-*.xlsx")
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo crear el archivo temporal.")

		return
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo copiar el archivo revisado.")

		return
	}

	if err := tmp.Close(); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo cerrar el archivo temporal.")

		return
	}

	summary, err := app.ImportPlantilla(s.cfg.Store, importOptions(r, tmp.Name()))
	if err != nil {
		s.addFlash(r, "error", err.Error())
		s.addFieldErrors(r, importFieldErrors(err))
		http.Redirect(w, r, "/importar", http.StatusSeeOther)

		return
	}

	s.addFlash(r, "ok", fmt.Sprintf("Plantilla importada: %s, %d pastores (%d creados, %d actualizados, %d sin cambios).",
		app.MonthLabel(summary.Month), summary.Pastors, summary.Created, summary.Updated, summary.Unchanged))

	for _, issue := range summary.Issues {
		s.addFlash(r, "aviso", fmt.Sprintf("Fila %d: %s", issue.Row, issue.Message))
	}

	http.Redirect(w, r, "/meses/"+summary.Month, http.StatusSeeOther)
}

// importOptions arma las opciones de importación con lo que trae el formulario, que es lo mismo al subir y al confirmar.
func importOptions(r *http.Request, file string) app.PlantillaOptions {
	return app.PlantillaOptions{
		File:       file,
		Month:      strings.TrimSpace(r.FormValue("mes")),
		USD:        strings.TrimSpace(r.FormValue("usd")),
		COP:        strings.TrimSpace(r.FormValue("cop")),
		Convention: r.FormValue("convencion"),
		Levels:     composeLevels(r),
		Names:      composeNames(r),
	}
}

// importHiddenFields repite, como campos ocultos de la revisión, lo que el tesorero eligió al subir el archivo.
func importHiddenFields(r *http.Request) []hiddenField {
	names := []string{"mes", "usd", "cop", "convencion"}
	for n := 1; n <= engine.TemplateSlots; n++ {
		names = append(names, fmt.Sprintf("nombre%d", n), fmt.Sprintf("nivel%d", n))
	}

	fields := make([]hiddenField, 0, len(names))

	for _, name := range names {
		if value := r.FormValue(name); value != "" {
			fields = append(fields, hiddenField{Name: name, Value: value})
		}
	}

	return fields
}

// composeNames toma las descripciones de las casillas temporales de los campos nombre1 a nombre4 del formulario.
func composeNames(r *http.Request) map[int]string {
	names := map[int]string{}

	for n := 1; n <= engine.TemplateSlots; n++ {
		if name := strings.TrimSpace(r.FormValue(fmt.Sprintf("nombre%d", n))); name != "" {
			names[n] = name
		}
	}

	return names
}

// composeLevels arma el texto de niveles de las casillas temporales ("1=sector,2=region") a
// partir de los campos nivel1, nivel2 y nivel3 del formulario.
func composeLevels(r *http.Request) string {
	parts := make([]string, 0, engine.TemplateSlots)

	for n := 1; n <= engine.TemplateSlots; n++ {
		if level := strings.TrimSpace(r.FormValue(fmt.Sprintf("nivel%d", n))); level != "" {
			parts = append(parts, fmt.Sprintf("%d=%s", n, level))
		}
	}

	return strings.Join(parts, ",")
}

// handleAcceso muestra la pantalla del código de acceso.
func (s *Server) handleAcceso(w http.ResponseWriter, r *http.Request) {
	if s.sessionFrom(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)

		return
	}

	s.renderAcceso(w, r, http.StatusOK, "")
}

// handleAccesoPost verifica el código y crea la sesión (solo POST, con Origin propio).
func (s *Server) handleAccesoPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)

		return
	}

	if !s.validCode(r.PostFormValue("codigo")) {
		s.renderAcceso(w, r, http.StatusUnauthorized, "El código de acceso no es correcto.")

		return
	}

	if _, err := s.newSession(w); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo crear la sesión.")

		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) renderAcceso(w http.ResponseWriter, r *http.Request, status int, errText string) {
	data := accesoData{Base: s.base(r, "Código de acceso", ""), Error: errText}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)

	if err := templates["acceso"].ExecuteTemplate(w, "layout", data); err != nil {
		fmt.Fprintf(s.cfg.Log, "error al renderizar acceso: %v\n", err)
	}
}

//go:embed static
var staticFS embed.FS

var staticTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".woff2": "font/woff2",
	".svg":   "image/svg+xml",
	".txt":   "text/plain; charset=utf-8",
}

// handleStatic sirve los recursos incluidos en el ejecutable (CSS, JS y fuentes).
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/static/")
	if name == "" || strings.Contains(name, "..") {
		http.NotFound(w, r)

		return
	}

	data, err := staticFS.ReadFile("static/" + name)
	if err != nil {
		http.NotFound(w, r)

		return
	}

	if typ, ok := staticTypes[strings.ToLower(path.Ext(name))]; ok {
		w.Header().Set("Content-Type", typ)
	}

	_, _ = w.Write(data)
}

// handleCambioPost registra un cambio de divisas del mes; las reglas (monedas distintas, montos, sin sobregiro) viven en el almacén.
func (s *Server) handleCambioPost(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	_, err := app.RecordExchange(s.cfg.Store, mes, app.ExchangeRequest{
		Date: r.PostFormValue("fecha"), Description: r.PostFormValue("descripcion"),
		FromCurrency: r.PostFormValue("entrego_moneda"), FromAmount: r.PostFormValue("entrego_monto"),
		ToCurrency: r.PostFormValue("recibio_moneda"), ToAmount: r.PostFormValue("recibio_monto"),
	})
	if err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
			return
		}
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", "Cambio de divisas registrado.")
	http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
}

// handleCambioAnularPost anula un cambio de divisas del mes por POST + PRG; comprueba que el cambio sea de ese mes.
func (s *Server) handleCambioAnularPost(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	exchanges, listErr := s.cfg.Store.Exchanges(mes)
	if err != nil || listErr != nil {
		s.renderError(w, r, http.StatusNotFound, "Ese cambio de divisas no existe en este mes.")
		return
	}
	found := false
	for _, exchange := range exchanges {
		found = found || exchange.ID == id
	}
	if !found {
		s.renderError(w, r, http.StatusNotFound, "Ese cambio de divisas no existe en este mes.")
		return
	}
	if err := s.cfg.Store.DeleteExchange(id); err != nil {
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", "Cambio de divisas anulado.")
	http.Redirect(w, r, "/meses/"+mes+"/asientos", http.StatusSeeOther)
}

// handleCierre muestra la revisión para cerrar el mes, o su cierre si ya está cerrado.
func (s *Server) handleCierre(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	overview, ok, err := s.monthOverview(mes)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
		return
	}

	data := cierreData{Base: s.base(r, "Cierre de "+app.MonthLabel(mes), ""), Mes: mes, Label: app.MonthLabel(mes), Section: "cierre", Book: overview.FromBook}
	if !overview.FromBook {
		data.Review, err = app.ReviewClose(s.cfg.Store, mes)
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		if data.Review.Closure != nil {
			data.ClosedOn = app.LongDateLabel(data.Review.Closure.ClosedAt)
		}
	}

	s.render(w, r, "cierre", data)
}

// handleCierrePost cierra el mes: el saldo no puede ser negativo, y si quedan deducciones por pagar hay que aceptarlo.
func (s *Server) handleCierrePost(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	back := "/meses/" + mes + "/cierre"

	review, err := app.ReviewClose(s.cfg.Store, mes)
	if err != nil {
		if errors.Is(err, store.ErrNoMonth) {
			s.renderError(w, r, http.StatusNotFound, "Ese mes no está en la base.")
			return
		}
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	if len(review.Pending) > 0 && r.PostFormValue("aceptar_pendientes") != "si" {
		s.addFlash(r, "error", "Quedan deducciones por pagar: pague o acepte cerrar con ellas pendientes.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	if _, err := app.CloseMonth(s.cfg.Store, mes); err != nil {
		s.addFlash(r, "error", err.Error())
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	s.addFlash(r, "ok", "Mes cerrado: el mes siguiente abre con este saldo. Importe sus reportes para empezarlo.")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// handleCierreReabrirPost reabre un mes cerrado para corregirlo.
func (s *Server) handleCierreReabrirPost(w http.ResponseWriter, r *http.Request) {
	mes := r.PathValue("mes")
	if !monthShape.MatchString(mes) {
		s.renderError(w, r, http.StatusNotFound, "Ese mes no existe.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	if err := app.ReopenMonth(s.cfg.Store, mes); err != nil {
		s.addFlash(r, "error", err.Error())
	} else {
		s.addFlash(r, "ok", "Mes reabierto: ya puede corregirlo.")
	}

	http.Redirect(w, r, "/meses/"+mes+"/cierre", http.StatusSeeOther)
}
