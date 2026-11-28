package web

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/internal/platform"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// maxCopias es cuántas copias de seguridad se conservan como máximo; se podan las más antiguas.
const maxCopias = 10

// copiaInfo resume una copia de seguridad listada en la pantalla de Copias.
type copiaInfo struct {
	Nombre string
	Fecha  string
	Tamano string
}

type copiasData struct {
	Base   baseData
	Copias []copiaInfo
}

type salirData struct {
	Base baseData
}

type salidaData struct {
	Base baseData
}

// crearCopiaDeSeguridad copia la base abierta a copiasDir con VACUUM INTO, usando el nombre
// datos-AAAAMMDD-HHMMSS.sqlite (con sufijo -n si ya existe uno con ese nombre), registra la
// operación en el log y poda para conservar solo las últimas maxCopias. Devuelve el nombre del
// archivo creado.
func crearCopiaDeSeguridad(st *store.Store, copiasDir string) (string, error) {
	if err := os.MkdirAll(copiasDir, 0o700); err != nil {
		return "", err
	}

	base := "datos-" + time.Now().Format("20060102-150405")
	dest := filepath.Join(copiasDir, base+".sqlite")
	if _, err := os.Stat(dest); err == nil {
		for n := 1; ; n++ {
			candidato := filepath.Join(copiasDir, fmt.Sprintf("%s-%d.sqlite", base, n))
			if _, err := os.Stat(candidato); os.IsNotExist(err) {
				dest = candidato
				break
			}
		}
	}

	nombre := filepath.Base(dest)
	if err := st.BackupInto(dest); err != nil {
		platform.Logf("COPIA destino=%s metodo=VACUUM_INTO estado=error", nombre)
		return "", err
	}

	platform.Logf("COPIA destino=%s metodo=VACUUM_INTO estado=ok", nombre)
	podarCopias(copiasDir)

	return nombre, nil
}

// podarCopias conserva solo las maxCopias copias más recientes de datos-*.sqlite en copiasDir,
// ordenadas por fecha de modificación (la más nueva primero).
func podarCopias(copiasDir string) {
	type entrada struct {
		path string
		info os.FileInfo
	}

	entries, err := os.ReadDir(copiasDir)
	if err != nil {
		return
	}

	var copias []entrada
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "datos-") || !strings.HasSuffix(e.Name(), ".sqlite") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		copias = append(copias, entrada{filepath.Join(copiasDir, e.Name()), info})
	}

	sort.Slice(copias, func(i, j int) bool {
		ti, tj := copias[i].info.ModTime(), copias[j].info.ModTime()
		if ti.Equal(tj) {
			return copias[i].info.Name() < copias[j].info.Name()
		}
		return ti.After(tj) // más nuevo primero
	})

	for i := maxCopias; i < len(copias); i++ {
		_ = os.Remove(copias[i].path)
	}
}

// handleCopias lista las copias de seguridad disponibles.
func (s *Server) handleCopias(w http.ResponseWriter, r *http.Request) {
	copiasDir := s.copiesDir

	type entrada struct {
		nombre string
		info   os.FileInfo
	}

	var entradas []entrada
	if es, err := os.ReadDir(copiasDir); err == nil {
		for _, e := range es {
			if e.IsDir() || !strings.HasPrefix(e.Name(), "datos-") || !strings.HasSuffix(e.Name(), ".sqlite") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			entradas = append(entradas, entrada{e.Name(), info})
		}
	}

	sort.Slice(entradas, func(i, j int) bool {
		ti, tj := entradas[i].info.ModTime(), entradas[j].info.ModTime()
		if ti.Equal(tj) {
			return entradas[i].nombre > entradas[j].nombre
		}
		return ti.After(tj)
	})

	copias := make([]copiaInfo, 0, len(entradas))
	for _, e := range entradas {
		copias = append(copias, copiaInfo{
			Nombre: e.nombre,
			Fecha:  e.info.ModTime().Format("02/01/2006 15:04:05"),
			Tamano: tamañoLegible(e.info.Size()),
		})
	}

	s.render(w, r, "copias", copiasData{Base: s.base(r, "Copias de seguridad", "copias"), Copias: copias})
}

// handleCopiasRestaurar reemplaza la base activa por una copia de seguridad válida. La ruta del
// archivo la construye el servidor a partir del nombre listado; nunca se usa texto del usuario
// para armar rutas del sistema de archivos.
func (s *Server) handleCopiasRestaurar(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo leer el formulario.")

		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	copia := strings.TrimSpace(r.PostFormValue("copia"))
	copiasDir := s.copiesDir

	if !copiaEsValida(copia, copiasDir) {
		s.addFlash(r, "error", "Esa copia no existe o no se puede restaurar.")
		http.Redirect(w, r, "/copias", http.StatusSeeOther)

		return
	}

	target := filepath.Join(copiasDir, copia)
	if err := store.ValidarBaseSAFIPUV(target); err != nil {
		platform.Logf("RESTAURACION origen=%s estado=rechazado", copia)
		s.addFlash(r, "error", "La copia seleccionada no es una base de datos de SAFIPUV válida.")
		http.Redirect(w, r, "/copias", http.StatusSeeOther)

		return
	}

	// Antes de reemplazar, guardar una copia del estado actual.
	if _, err := crearCopiaDeSeguridad(s.cfg.Store, copiasDir); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo hacer la copia de seguridad previa a la restauración.")

		return
	}

	dbPath := s.cfg.Store.Path()
	if dbPath == "" {
		s.renderError(w, r, http.StatusInternalServerError, "La base activa no es un archivo: no se puede restaurar sobre ella.")

		return
	}

	if err := s.cfg.Store.Close(); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo cerrar la base activa.")

		return
	}

	// Escribir en un temporal del mismo sistema de archivos y renombrar para reemplazar de forma
	// atómica. Se eliminan los archivos auxiliares de WAL de la base anterior.
	tmp, err := os.CreateTemp(copiasDir, "safipuv-restaurar-*.sqlite")
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo preparar la restauración.")

		return
	}
	tmpPath := tmp.Name()

	if err := copiarArchivo(target, tmpPath); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo leer la copia seleccionada.")

		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo preparar la restauración.")

		return
	}

	for _, sufijo := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(dbPath + sufijo)
	}
	if err := os.Rename(tmpPath, dbPath); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo reemplazar la base de datos.")

		return
	}

	nueva, err := store.Open(dbPath)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "La base restaurada no se pudo abrir.")

		return
	}
	s.cfg.Store = nueva

	platform.Logf("RESTAURACION origen=%s estado=ok", copia)
	s.addFlash(r, "ok", "Base restaurada desde la copia seleccionada.")
	http.Redirect(w, r, "/copias", http.StatusSeeOther)
}

// copiaEsValida confirma que nombre es un archivo de datos-*.sqlite listado en copiasDir. Solo
// acepta nombres generados por el servidor; nunca rutas ni texto libre del usuario.
func copiaEsValida(nombre, copiasDir string) bool {
	if nombre == "" || strings.ContainsAny(nombre, "/\\") || nombre == "." || nombre == ".." {
		return false
	}
	if !strings.HasPrefix(nombre, "datos-") || !strings.HasSuffix(nombre, ".sqlite") {
		return false
	}

	target := filepath.Join(copiasDir, nombre)
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		return false
	}

	return true
}

// copiarArchivo copia src en dst.
func copiarArchivo(src, dst string) error {
	entrada, err := os.Open(src)
	if err != nil {
		return err
	}
	defer entrada.Close()

	salida, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer salida.Close()

	if _, err := io.Copy(salida, entrada); err != nil {
		return err
	}

	return salida.Close()
}

// tamañoLegible expresa una cantidad de bytes en B, KB, MB o GB.
func tamañoLegible(bytes int64) string {
	const unit = 1024
	unidades := []string{"B", "KB", "MB", "GB"}
	val := float64(bytes)
	i := 0

	for val >= unit && i < len(unidades)-1 {
		val /= unit
		i++
	}

	if i == 0 {
		return fmt.Sprintf("%d B", bytes)
	}

	return fmt.Sprintf("%.2f %s", val, unidades[i])
}

// handleSalir muestra la página de confirmación antes de cerrar la sesión.
func (s *Server) handleSalir(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "salir", salirData{Base: s.base(r, "Salir de SAFIPUV", "salir")})
}

// handleSalirPost cierra SAFIPUV de forma ordenada: guarda una copia de seguridad, apaga el
// servidor web, cierra la base de datos, libera el bloqueo de instancia única y cierra el
// registro. Responde con una página de confirmación y luego el proceso termina.
// Requiere sesión, CSRF y mismo origen.
func (s *Server) handleSalirPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "No se pudo leer el formulario.")

		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "Sesión inválida: vuelva a entrar con el código de acceso.", http.StatusForbidden)

		return
	}

	// Copia de seguridad antes de salir. Si falla, se registra pero no se detiene el apagado.
	if copiasDir := s.copiesDir; copiasDir != "" {
		if _, err := crearCopiaDeSeguridad(s.cfg.Store, copiasDir); err != nil {
			platform.Logf("SALIDA copia_de_seguridad=error %v", err)
		}
	}

	s.cerrarSesion(w, r)

	// La página de despedida no muestra la barra de navegación ni la identidad: ya no hay sesión.
	base := s.base(r, "Ha salido de SAFIPUV", "")
	base.Authed, base.Identity = false, nil
	s.render(w, r, "salida", salidaData{Base: base})
	platform.Logf("SALIDA estado=ok")

	// Apagado ordenado del proceso completo (requisito 6). En uso real Wait() (en serve)
	// regresa, se ejecuta Shutdown, serve cierra el bloqueo y el registro, run cierra la base
	// y el proceso termina con código 0. En pruebas con httptest no se llama Wait(), por lo
	// que el servidor de prueba sigue operativo.
	// El servidor espera unos segundos para que el navegador alcance a pedir la hoja de estilos y el logo de esta
	// página: si se apagara de inmediato, la despedida se vería sin formato.
	if s.shutdownDelay <= 0 {
		s.RequestShutdown()

		return
	}

	time.AfterFunc(s.shutdownDelay, s.RequestShutdown)
}

// handleSalida muestra la confirmación de salida (página pública tras cerrar la sesión).
func (s *Server) handleSalida(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "salida", salidaData{Base: s.base(r, "Ha salido de SAFIPUV", "")})
}

// cerrarSesion elimina la sesión del servidor y borra su cookie de la respuesta.
func (s *Server) cerrarSesion(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return
	}

	s.mu.Lock()
	delete(s.sessions, cookie.Value)
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}
