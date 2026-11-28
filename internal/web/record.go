package web

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/internal/app"
)

type recordData struct {
	Base  baseData
	View  *app.PastorRecordView
	Years []yearTab
	Year  int
}

type yearTab struct {
	Year   int
	Active bool
}

// yearsWithData son los años que tienen algún mes cargado, del más reciente al más antiguo.
func (s *Server) yearsWithData() ([]int, error) {
	overviews, err := s.cfg.Store.MonthOverviews()
	if err != nil {
		return nil, err
	}

	seen := map[int]bool{}

	var years []int

	for _, overview := range overviews {
		year := mustYear(overview.Month)
		if !seen[year] {
			seen[year] = true
			years = append(years, year)
		}
	}

	sort.Sort(sort.Reverse(sort.IntSlice(years)))

	return years, nil
}

// chosenYear toma el año de ?anio= (validado) o el del último mes cargado.
func (s *Server) chosenYear(r *http.Request) (int, []int, bool) {
	years, err := s.yearsWithData()
	if err != nil || len(years) == 0 {
		return 0, nil, false
	}

	text := strings.TrimSpace(r.URL.Query().Get("anio"))
	if text == "" {
		return years[0], years, true
	}

	year, err := strconv.Atoi(text)
	if err != nil || year < 2000 || year > 2100 {
		return 0, years, false
	}

	return year, years, true
}

// handleRecord muestra el récord de cada pastor en un año: en qué meses entregó y cuánto.
func (s *Server) handleRecord(w http.ResponseWriter, r *http.Request) {
	year, years, ok := s.chosenYear(r)
	if len(years) == 0 {
		s.render(w, r, "record", recordData{Base: s.base(r, "Récord de pastores", "record")})

		return
	}

	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Ese año no existe.")

		return
	}

	view, err := app.PastorRecord(s.cfg.Store, year)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	data := recordData{Base: s.base(r, "Récord de pastores", "record"), View: view, Year: year}
	for _, y := range years {
		data.Years = append(data.Years, yearTab{Year: y, Active: y == year})
	}

	s.render(w, r, "record", data)
}

// handleRecordExcel descarga el récord de pastores del año.
func (s *Server) handleRecordExcel(w http.ResponseWriter, r *http.Request) {
	year, years, ok := s.chosenYear(r)
	if len(years) == 0 {
		s.renderError(w, r, http.StatusNotFound, "Aún no hay meses: importe el primero.")

		return
	}

	if !ok {
		s.renderError(w, r, http.StatusNotFound, "Ese año no existe.")

		return
	}

	view, err := app.PastorRecord(s.cfg.Store, year)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())

		return
	}

	if err := serveExcel(w, s.cfg.DataDir, app.PastorRecordTable(view), fmt.Sprintf("record-pastores-%04d.xlsx", year)); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
	}
}
