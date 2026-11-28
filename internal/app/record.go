package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/export"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// PastorRecordRow es el récord de un pastor en un año: en qué meses entregó algo y cuánto en total, en cada moneda.
type PastorRecordRow struct {
	ID, Cedula, Church, Pastor string
	Months                     map[string]bool // AAAA-MM → entregó algo ese mes
	Delivered                  int             // cuántos meses entregó
	Last                       string          // el último mes con entrega
	Total                      accounting.Balance
}

// PastorRecordView es el reporte de récord de pastores de un año.
type PastorRecordView struct {
	Year           int
	Months         []string // los doce meses del año
	MonthsWithData int      // los meses del año que están cargados: contra ellos se mide el cumplimiento
	Rows           []PastorRecordRow
	Perfect        int // pastores que entregaron en todos los meses cargados
}

// PastorRecord arma el récord de cada pastor en un año con las mismas matrices por ofrenda (y la misma regla de
// identidad: la cédula, o el nombre en el historial del libro) que usan las demás pantallas.
func PastorRecord(db *store.Store, year int) (*PastorRecordView, error) {
	view := &PastorRecordView{Year: year}

	for month := 1; month <= 12; month++ {
		view.Months = append(view.Months, fmt.Sprintf("%04d-%02d", year, month))
	}

	overviews, err := db.MonthOverviews()
	if err != nil {
		return nil, err
	}

	for _, overview := range overviews {
		if strings.HasPrefix(overview.Month, fmt.Sprintf("%04d-", year)) {
			view.MonthsWithData++
		}
	}

	byID := map[string]*PastorRecordRow{}

	for _, key := range engine.Order {
		matrix, err := db.OfferingMatrix(key, year)
		if err != nil {
			return nil, err
		}

		for _, row := range matrix.Rows {
			item := byID[row.ID]
			if item == nil {
				item = &PastorRecordRow{ID: row.ID, Cedula: row.Cedula, Church: row.Church, Pastor: row.Pastor, Months: map[string]bool{}, Total: accounting.Zero()}
				byID[row.ID] = item
			}

			item.Total = item.Total.Plus(row.Total)

			for month, balance := range row.ByMonth {
				if balance.VES.Sign() != 0 || balance.USD.Sign() != 0 || balance.COP.Sign() != 0 {
					item.Months[month] = true
				}
			}
		}
	}

	for _, item := range byID {
		for month := range item.Months {
			item.Delivered++

			if month > item.Last {
				item.Last = month
			}
		}

		if view.MonthsWithData > 0 && item.Delivered >= view.MonthsWithData {
			view.Perfect++
		}

		view.Rows = append(view.Rows, *item)
	}

	// Más meses entregados primero; a igualdad, por nombre.
	sort.Slice(view.Rows, func(a, b int) bool {
		if view.Rows[a].Delivered != view.Rows[b].Delivered {
			return view.Rows[a].Delivered > view.Rows[b].Delivered
		}

		return view.Rows[a].Pastor < view.Rows[b].Pastor
	})

	return view, nil
}

// PastorRecordTable arma la tabla de Excel del récord de pastores: los doce meses con una «X» donde entregó, el
// total de meses y los totales por moneda (sin convertir).
func PastorRecordTable(view *PastorRecordView) export.Table {
	headers := []string{"PASTOR", "CÉDULA", "IGLESIA"}
	for _, month := range view.Months {
		headers = append(headers, strings.ToUpper(MonthShort(month)))
	}

	headers = append(headers, "MESES", "ÚLTIMO MES", "TOTAL Bs", "TOTAL USD", "TOTAL COP")

	rows := make([][]any, 0, len(view.Rows))

	for _, item := range view.Rows {
		row := []any{item.Pastor, item.Cedula, item.Church}

		for _, month := range view.Months {
			if item.Months[month] {
				row = append(row, "X")
			} else {
				row = append(row, nil)
			}
		}

		row = append(row, float64(item.Delivered), MonthLabelOrEmpty(item.Last), excelAmount(item.Total.VES), excelAmount(item.Total.USD), excelAmount(item.Total.COP))
		rows = append(rows, row)
	}

	title := fmt.Sprintf("Récord de pastores %d: meses con entrega y totales por moneda, sin convertir (%d de %d meses cargados)", view.Year, view.MonthsWithData, len(view.Months))

	return export.Table{Title: title, Headers: headers, Rows: rows}
}

// MonthLabelOrEmpty escribe un mes en letras, o nada si no hay.
func MonthLabelOrEmpty(month string) string {
	if month == "" {
		return ""
	}

	return MonthLabel(month)
}
