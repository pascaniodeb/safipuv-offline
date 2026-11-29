package app

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/contabilidad"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// ImportResult es lo que dejó una importación de egresos.
type ImportResult struct {
	Count         int      // egresos registrados
	IgnoredIncome int      // cuentas de ingreso con monto que la hoja traía y no se registraron: ya se calculan solas
	Problems      []string // «E-121: …»; si hay alguno, no se registró nada
}

// ImportPostings lee la hoja oficial de contabilidad (la misma que se exporta) y registra como asientos los egresos
// del mes, uno por cuenta, o ninguno si alguna cuenta tiene un error. Los ingresos de la hoja se leen pero no se
// registran: los de los reportes ya están y el saldo de apertura se fija en la pantalla Contabilidad.
func ImportPostings(db *store.Store, month, path string) (ImportResult, error) {
	if !monthFormat.MatchString(month) {
		return ImportResult{}, fmt.Errorf("el mes debe ser AAAA-MM: %q", month)
	}

	statement, err := contabilidad.Read(path)
	if err != nil {
		return ImportResult{}, fmt.Errorf("no se pudo leer la hoja de contabilidad: %w", err)
	}

	if err := checkSheetMonth(statement, month); err != nil {
		return ImportResult{}, err
	}

	date, err := postingDate(statement, month)
	if err != nil {
		return ImportResult{}, err
	}

	var (
		postings []store.Posting
		codes    []string
		ignored  int
	)

	for _, line := range statement.Lines {
		if !hasAmount(line) {
			continue
		}

		switch {
		case strings.HasPrefix(line.Code, "E-"):
			postings = append(postings, store.Posting{
				Month: month, Date: date, Code: line.Code, Concept: AccountName(line.Code), Reference: line.Reference,
				Amount: accounting.NewBalance(orZero(line.VES), orZero(line.USD), orZero(line.COP)),
			})
			codes = append(codes, line.Code)
		case line.Code != "I-100":
			ignored++
		}
	}

	// Las reglas del almacén (cuenta, mes, montos): todos los problemas a la vez, con su cuenta, antes de guardar nada.
	var problems []string

	invalid := db.CheckEntries(postings)
	for i := range postings {
		if err := invalid[i]; err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s", codes[i], err.Error()))
		}
	}

	if len(problems) > 0 {
		sort.Strings(problems)

		return ImportResult{Problems: problems, IgnoredIncome: ignored}, nil
	}

	if len(postings) == 0 {
		return ImportResult{}, errors.New("la hoja no trae ningún egreso (cuentas E-121 a E-142 con monto)")
	}

	ids, err := db.PostEntries(postings)
	if err != nil {
		var failed *store.PostingError
		if errors.As(err, &failed) {
			return ImportResult{Problems: []string{fmt.Sprintf("%s: %s", codes[failed.Index], failed.Err.Error())}}, nil
		}

		return ImportResult{}, err
	}

	return ImportResult{Count: len(ids), IgnoredIncome: ignored}, nil
}

func hasAmount(line contabilidad.Line) bool {
	for _, value := range []*big.Rat{line.VES, line.USD, line.COP} {
		if value != nil && value.Sign() != 0 {
			return true
		}
	}

	return false
}

// checkSheetMonth rechaza una hoja que dice ser de otro mes que el elegido: es el error más fácil de cometer.
func checkSheetMonth(statement *contabilidad.Statement, month string) error {
	for _, day := range []time.Time{statement.From, statement.To} {
		if day.IsZero() {
			continue
		}

		if got := day.Format("2006-01"); got != month {
			return fmt.Errorf("la hoja es de %s y usted eligió %s: corrija las fechas de la hoja o elija el mes correcto", MonthLabel(got), MonthLabel(month))
		}
	}

	return nil
}

// postingDate es la fecha de los egresos: el cierre de la hoja, o el último día del mes si no lo trae.
func postingDate(statement *contabilidad.Statement, month string) (string, error) {
	if !statement.To.IsZero() {
		return statement.To.Format("2006-01-02"), nil
	}

	first, err := time.Parse("2006-01", month)
	if err != nil {
		return "", fmt.Errorf("el mes debe ser AAAA-MM: %q", month)
	}

	return first.AddDate(0, 1, -1).Format("2006-01-02"), nil
}
