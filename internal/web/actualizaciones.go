package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/pascaniodeb/safipuv-offline/internal/platform"
	"github.com/pascaniodeb/safipuv-offline/internal/update"
)

// Updater busca y descarga versiones nuevas. update.Client es la implementación real; las pruebas inyectan otra.
type Updater interface {
	Latest(ctx context.Context) (update.Release, error)
	Fetch(ctx context.Context, current string, release update.Release) ([]byte, error)
}

// updateState es lo último que se averiguó al buscar una actualización (solo en memoria).
type updateState struct {
	Checked   bool
	CheckedAt time.Time
	Release   update.Release
	Newer     bool
	Message   string // error ya explicado para el tesorero; vacío si todo salió bien
}

type actualizacionesData struct {
	Base        baseData
	Version     string
	Development bool
	State       updateState
}

type actualizandoData struct {
	Base    baseData
	Version string
}

// updateMessage explica un fallo de actualización en palabras del tesorero; el detalle va al registro.
func updateMessage(err error) string {
	switch {
	case errors.Is(err, update.ErrOffline):
		return "No se pudo conectar con GitHub. Revise su conexión a internet e intente de nuevo."
	case errors.Is(err, update.ErrNoRelease):
		return "Todavía no hay ninguna versión publicada."
	case errors.Is(err, update.ErrBadSignature), errors.Is(err, update.ErrBadChecksum), errors.Is(err, update.ErrBadArchive):
		return "La versión descargada no pasó la verificación de seguridad y no se instaló. Nada cambió en su programa."
	case errors.Is(err, update.ErrDevelopment):
		return "Esta es una versión de desarrollo: no se actualiza sola."
	case errors.Is(err, update.ErrNotNewer):
		return "Ya tiene la versión más reciente."
	default:
		return "No se pudo completar la actualización. Su programa y sus datos siguen como estaban."
	}
}

func (s *Server) updater() Updater {
	if s.cfg.Updater != nil {
		return s.cfg.Updater
	}

	return &update.Client{}
}

func (s *Server) exePath() (string, error) {
	if s.cfg.ExePath != "" {
		return s.cfg.ExePath, nil
	}

	return os.Executable()
}

func (s *Server) relaunch() error {
	if s.cfg.Relaunch != nil {
		return s.cfg.Relaunch()
	}

	exe, err := s.exePath()
	if err != nil {
		return err
	}

	return platform.Relaunch(exe, "SAFIPUV_REINICIO=1")
}

func (s *Server) updateSnapshot() updateState {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.update
}

func (s *Server) setUpdateState(state updateState) {
	s.mu.Lock()
	s.update = state
	s.mu.Unlock()
}

// handleActualizaciones muestra la versión instalada y el resultado de la última búsqueda.
func (s *Server) handleActualizaciones(w http.ResponseWriter, r *http.Request) {
	_, isBuild := update.BuildNumber(s.cfg.Version)

	s.render(w, r, "actualizaciones", actualizacionesData{
		Base: s.base(r, "Actualizaciones", "actualizaciones"), Version: s.cfg.Version, Development: !isBuild, State: s.updateSnapshot(),
	})
}

// handleActualizacionesBuscar consulta GitHub (único momento en que el programa sale a internet, y solo porque el
// tesorero lo pidió) y guarda el resultado.
func (s *Server) handleActualizacionesBuscar(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	state := updateState{Checked: true, CheckedAt: time.Now()}

	release, err := s.updater().Latest(ctx)
	if err == nil {
		state.Release = release
		state.Newer, err = update.Newer(s.cfg.Version, release)
	}

	if err != nil {
		fmt.Fprintf(s.cfg.Log, "ACTUALIZACION buscar: %v\n", err)
		state.Message = updateMessage(err)
	}

	s.setUpdateState(state)
	http.Redirect(w, r, "/actualizaciones", http.StatusSeeOther)
}

// handleActualizacionesInstalar hace una copia de seguridad, descarga y verifica la versión encontrada, reemplaza el
// ejecutable y reabre el programa. Si algo falla antes de reemplazar, no cambia nada.
func (s *Server) handleActualizacionesInstalar(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	state := s.updateSnapshot()
	if !state.Checked || !state.Newer {
		s.addFlash(r, "error", "Primero busque una actualización.")
		http.Redirect(w, r, "/actualizaciones", http.StatusSeeOther)

		return
	}

	if !s.updating.TryLock() {
		s.addFlash(r, "error", "Ya hay una actualización en curso.")
		http.Redirect(w, r, "/actualizaciones", http.StatusSeeOther)

		return
	}

	defer s.updating.Unlock()

	fail := func(err error) {
		fmt.Fprintf(s.cfg.Log, "ACTUALIZACION instalar: %v\n", err)
		state.Message = updateMessage(err)
		s.setUpdateState(state)
		http.Redirect(w, r, "/actualizaciones", http.StatusSeeOther)
	}

	// Antes de tocar nada, una copia de seguridad de los datos.
	if s.copiesDir != "" {
		if _, err := crearCopiaDeSeguridad(s.cfg.Store, s.copiesDir); err != nil {
			fail(fmt.Errorf("copia de seguridad previa: %w", err))

			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()

	exe, err := s.updater().Fetch(ctx, s.cfg.Version, state.Release)
	if err != nil {
		fail(err)

		return
	}

	path, err := s.exePath()
	if err != nil {
		fail(err)

		return
	}

	if err := update.Install(path, exe); err != nil {
		fail(err)

		return
	}

	fmt.Fprintf(s.cfg.Log, "ACTUALIZACION instalada: %s\n", state.Release.Tag)

	base := s.base(r, "Actualizando", "")
	base.Authed, base.Identity = false, nil
	s.render(w, r, "actualizando", actualizandoData{Base: base, Version: state.Release.Tag})

	// La copia nueva espera a que esta termine y toma su lugar; esta se apaga con la misma espera de la despedida.
	if err := s.relaunch(); err != nil {
		fmt.Fprintf(s.cfg.Log, "ACTUALIZACION reabrir: %v\n", err)
	}

	if s.shutdownDelay <= 0 {
		s.RequestShutdown()

		return
	}

	time.AfterFunc(s.shutdownDelay, s.RequestShutdown)
}
