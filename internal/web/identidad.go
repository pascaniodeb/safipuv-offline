package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/internal/catalogo"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// identityView es lo que el encabezado muestra de a quién pertenece el programa.
type identityView struct {
	FullName string
	Sector   string
	District string
	Region   string
}

// identityOf lee la identidad registrada y arma su vista; nil si aún no se registró.
func (s *Server) identityOf() *identityView {
	identity, ok, err := s.cfg.Store.Identity()
	if err != nil || !ok {
		return nil
	}

	view := &identityView{FullName: identity.FullName(), Sector: identity.SectorCode}

	if place, found := catalogo.Ubicar(identity.SectorCode); found {
		view.Sector, view.District, view.Region = place.Sector.Nombre, place.Distrito.Nombre, place.Region.Nombre
	}

	return view
}

type identidadData struct {
	Base       baseData
	Regions    []catalogo.Region
	Values     store.Identity
	RegionCode string
	DistrictCd string
	Registered bool
}

func (s *Server) identidadData(r *http.Request, values store.Identity, registered bool) identidadData {
	title := "Bienvenida"
	if registered {
		title = "Mis datos"
	}

	data := identidadData{Base: s.base(r, title, "identidad"), Regions: catalogo.Regiones(), Values: values, Registered: registered}

	if place, ok := catalogo.Ubicar(values.SectorCode); ok {
		data.RegionCode, data.DistrictCd = place.Region.Codigo, place.Distrito.Codigo
	}

	return data
}

// handleIdentidad muestra el formulario de primer arranque (o, ya registrado, para corregir los datos).
func (s *Server) handleIdentidad(w http.ResponseWriter, r *http.Request) {
	identity, registered, err := s.cfg.Store.Identity()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}

	if !registered {
		identity = store.Identity{Nationality: "V"}
	}

	s.render(w, r, "identidad", s.identidadData(r, identity, registered))
}

// handleIdentidadPost valida y guarda. Si hay errores, vuelve a mostrar el formulario con lo escrito y el error junto
// a cada campo (todos a la vez).
func (s *Server) handleIdentidadPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario inválido.", http.StatusBadRequest)
		return
	}

	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)
		return
	}

	values := store.Identity{
		SectorCode:  strings.TrimSpace(r.PostFormValue("sector")),
		FirstNames:  r.PostFormValue("nombres"),
		LastNames:   r.PostFormValue("apellidos"),
		Nationality: r.PostFormValue("nacionalidad"),
		Cedula:      r.PostFormValue("cedula"),
	}

	clean, errs := store.CleanIdentity(values)
	if _, ok := catalogo.Ubicar(clean.SectorCode); !ok && errs["sector"] == "" {
		errs["sector"] = "Ese sector no existe. Elija uno de la lista."
	}

	if len(errs) > 0 {
		_, registered, _ := s.cfg.Store.Identity()
		data := s.identidadData(r, clean, registered)
		data.Base.FieldErrors = errs
		data.Base.Flashes = append(data.Base.Flashes, flash{Kind: "error", Text: "Revise los campos indicados."})

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)

		if err := templates["identidad"].ExecuteTemplate(w, "layout", data); err != nil {
			fmt.Fprintf(s.cfg.Log, "error al renderizar identidad: %v\n", err)
		}

		return
	}

	if err := s.cfg.Store.SaveIdentity(clean); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}

	s.addFlash(r, "ok", "Datos guardados.")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
