package app

import (
	"fmt"
	"regexp"

	"github.com/pascaniodeb/safipuv-offline/plantilla"
	"github.com/pascaniodeb/safipuv-offline/store"
)

var monthFormat = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)

// NextMonth devuelve el mes que sigue a AAAA-MM.
func NextMonth(month string) string {
	var year, number int
	if _, err := fmt.Sscanf(month, "%d-%d", &year, &number); err != nil {
		return ""
	}

	number++
	if number > 12 {
		year, number = year+1, 1
	}

	return fmt.Sprintf("%04d-%02d", year, number)
}

// ReportTemplate arma la plantilla de importación de reportes del mes (con el formato de v4), con los pastores del
// último mes cargado ya escritos. Sin mes, usa el siguiente al último que hay. Devuelve el archivo y el mes.
func ReportTemplate(db *store.Store, month string) ([]byte, string, error) {
	if month != "" && !monthFormat.MatchString(month) {
		return nil, "", fmt.Errorf("el mes debe ser AAAA-MM: %q", month)
	}

	roster, last, err := db.Roster()
	if err != nil {
		return nil, "", err
	}

	if month == "" {
		overviews, err := db.MonthOverviews()
		if err != nil {
			return nil, "", err
		}

		switch {
		case len(overviews) > 0:
			month = NextMonth(overviews[0].Month) // del más reciente al más antiguo
		case last != "":
			month = NextMonth(last)
		}
	}

	rows := make([]plantilla.TemplateRow, len(roster))
	for i, row := range roster {
		rows[i] = plantilla.TemplateRow{Church: row.Church, Code: row.ChurchCode, Cedula: row.Cedula, Kind: row.Kind, Pastor: row.Pastor}
	}

	data, err := plantilla.WriteTemplate(plantilla.TemplateOptions{Month: month, Rows: rows})

	return data, month, err
}
