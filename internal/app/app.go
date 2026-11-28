// Package app es la lógica de las operaciones del tesorero que comparten la terminal y la
// interfaz local: importar un mes de la plantilla de v4, calcular el reporte del mes, fijar la
// convención y listar los meses. Ninguna interfaz duplica reglas: aquí vive el qué; en cada
// una, solo el cómo se muestra.
package app

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// LevelLabel es el nombre de un nivel en español, como se muestra.
func LevelLabel(level string) string {
	switch level {
	case "sector":
		return "Sector"
	case "district":
		return "Distrito"
	case "region":
		return "Región"
	case "nation":
		return "Nacional"
	}

	return level
}

var monthNames = []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}

// MonthLabel escribe un mes en letras: "noviembre de 2026".
func MonthLabel(month string) string {
	year, number, ok := strings.Cut(month, "-")
	if !ok {
		return month
	}

	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || n > 12 {
		return month
	}

	return monthNames[n-1] + " de " + year
}

// MonthRangeLabel escribe un rango inclusivo de meses sin fechas ISO visibles.
func MonthRangeLabel(from, to string) string {
	fromYear, fromNumber, fromOK := strings.Cut(from, "-")
	toYear, toNumber, toOK := strings.Cut(to, "-")
	if !fromOK || !toOK || fromYear != toYear {
		return MonthLabel(from) + " a " + MonthLabel(to)
	}

	fromN, fromErr := strconv.Atoi(fromNumber)
	toN, toErr := strconv.Atoi(toNumber)
	if fromErr != nil || toErr != nil || fromN < 1 || fromN > 12 || toN < 1 || toN > 12 {
		return MonthLabel(from) + " a " + MonthLabel(to)
	}

	return monthNames[fromN-1] + " a " + monthNames[toN-1] + " de " + fromYear
}

// PercentText escribe un porcentaje sin ceros de más: 50, 12.5.
func PercentText(percent *big.Rat) string {
	text := percent.FloatString(2)
	text = strings.TrimRight(strings.TrimRight(text, "0"), ".")

	return text
}

// LongDateLabel escribe una fecha en letras: 27 de noviembre de 2026.
func LongDateLabel(t time.Time) string {
	return strconv.Itoa(t.Day()) + " de " + monthNames[int(t.Month())-1] + " de " + strconv.Itoa(t.Year())
}

func firstOf(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}

var shortMonthNames = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}

// MonthShort abrevia un mes AAAA-MM: «2026-07» → «jul».
func MonthShort(month string) string {
	var year, number int
	if _, err := fmt.Sscanf(month, "%d-%d", &year, &number); err != nil || number < 1 || number > 12 {
		return month
	}

	return shortMonthNames[number-1]
}
