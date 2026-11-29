// Package web sirve la interfaz local de safipuv-offline desde el mismo ejecutable: un
// servidor HTTP que escucha solo en 127.0.0.1, con las pantallas y sus recursos incluidos
// (embed), sin internet y sin nada que instalar. La protección es de una app local con datos
// financieros: código de acceso, cookie de sesión, CSRF, verificación de Origin y Host, y
// cabeceras de seguridad en cada respuesta.
package web

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pascaniodeb/safipuv-offline/internal/platform"
	"github.com/pascaniodeb/safipuv-offline/store"
)

const (
	// maxBodyBytes es el tope de una petición normal (formularios de texto).
	maxBodyBytes = 1 << 20
	// maxImportBytes es el tope de la importación de la plantilla .xlsx.
	maxImportBytes = 20 << 20
	// sessionCookie es el nombre de la cookie de sesión.
	sessionCookie = "safipuv_sesion"
)

// Config es la configuración del servidor local.
type Config struct {
	Store     *store.Store
	Port      int    // 0 elige un puerto libre al azar
	Code      string // código de acceso; vacío para generarlo
	Version   string
	NoBrowser bool
	Log       io.Writer              // registros: método, ruta y estado; nil va a os.Stderr
	OpenURL   func(url string) error // abre el navegador; nil usa el del sistema
	// DataDir es la carpeta de datos de SAFIPUV. Los temporales de descarga se escriben aquí
	// (nunca en /tmp) y siempre se borran. Vacío usa os.TempDir().
	DataDir string

	// Updater busca y descarga versiones nuevas; nil usa GitHub de verdad. ExePath es el ejecutable en uso (vacío:
	// el del proceso). Relaunch arranca la copia nueva tras instalar (nil: la real).
	Updater  Updater
	ExePath  string
	Relaunch func() error
}

// Server es el servidor local con la interfaz incluida.
type Server struct {
	cfg      Config
	code     string
	listener net.Listener
	server   *http.Server

	// shutdownDelay es la espera entre la despedida y el apagado; las pruebas la ponen en cero.
	shutdownDelay time.Duration

	update   updateState // lo último que se averiguó al buscar actualizaciones
	updating sync.Mutex  // una sola instalación a la vez

	mu       sync.Mutex
	sessions map[string]*session

	// copiesDir es la carpeta de copias de seguridad. Por defecto es platform.CopiesDir(); las
	// pruebas pueden sobrescribirla con un directorio temporal.
	copiesDir string

	// Freno a la fuerza bruta del código de acceso: tras failLimit intentos fallidos en
	// failWindow, cada intento duerme failSleep antes de responder.
	failWindow time.Duration
	failLimit  int
	failSleep  time.Duration
	failures   []time.Time

	// shutdownCh se cierra cuando se pide el cierre ordenado (botón "Salir de SAFIPUV") para
	// que Wait() regrese y el proceso termine.
	shutdownCh chan struct{}
}

// sessionTTL es lo que dura una sesión iniciada con el código de acceso.
const sessionTTL = 12 * time.Hour

// session es una sesión iniciada con el código de acceso: guarda su token CSRF, su creación y
// sus avisos pendientes (flash), nunca datos del tesorero.
type session struct {
	csrf        string
	created     time.Time
	flashes     []flash
	fieldErrors map[string]string
}

type flash struct {
	Kind string // "ok", "error" o "aviso"
	Text string
}

// New crea el servidor. Todavía no escucha: Start lo pone a correr.
func New(cfg Config) (*Server, error) {
	if cfg.Store == nil {
		return nil, fmt.Errorf("el servidor necesita una base abierta")
	}

	code := cfg.Code
	if code == "" {
		var err error

		code, err = randomCode()
		if err != nil {
			return nil, err
		}
	}

	if cfg.Log == nil {
		cfg.Log = os.Stderr
	}

	if cfg.DataDir == "" {
		cfg.DataDir = os.TempDir()
	}

	copiesDir, err := platform.CopiesDir()
	if err != nil {
		return nil, err
	}

	s := &Server{
		cfg: cfg, code: code, sessions: map[string]*session{}, copiesDir: copiesDir,
		shutdownCh: make(chan struct{}), shutdownDelay: 3 * time.Second,
		failWindow: 10 * time.Minute, failLimit: 5, failSleep: 5 * time.Second,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /acceso", s.handleAcceso)
	mux.HandleFunc("POST /acceso", s.checkOrigin(s.handleAccesoPost))
	mux.HandleFunc("GET /static/", s.handleStatic)
	mux.HandleFunc("GET /{$}", s.requireAuth(s.handleInicio))
	mux.HandleFunc("GET /fondos", s.requireAuth(s.handleFondos))
	mux.HandleFunc("GET /unica", s.requireAuth(s.handleUnica))
	mux.HandleFunc("GET /fondos/{fondo}", s.requireAuth(s.handleFondo))
	mux.HandleFunc("POST /fondos/{fondo}/apertura", s.requireAuth(s.checkOrigin(s.handleFondoApertura)))
	mux.HandleFunc("GET /fondos/{fondo}/excel", s.requireAuth(s.handleFondoExcel))
	mux.HandleFunc("GET /unica/excel", s.requireAuth(s.handleUnicaExcel))
	mux.HandleFunc("GET /cadena", s.requireAuth(s.handleCadena))
	mux.HandleFunc("GET /deduccion-especial", s.requireAuth(s.handleEmergencia))
	mux.HandleFunc("POST /deduccion-especial", s.requireAuth(s.checkOrigin(s.handleEmergenciaPost)))
	mux.HandleFunc("GET /deduccion-especial/{id}/revocar", s.requireAuth(s.handleRevocarEmergencia))
	mux.HandleFunc("POST /deduccion-especial/{id}/revocar", s.requireAuth(s.checkOrigin(s.handleRevocarEmergenciaPost)))
	mux.HandleFunc("GET /identidad", s.requireSession(s.handleIdentidad))
	mux.HandleFunc("POST /identidad", s.requireSession(s.checkOrigin(s.handleIdentidadPost)))
	mux.HandleFunc("GET /meses/{mes}", s.requireAuth(s.handleMes))
	mux.HandleFunc("POST /meses/{mes}/convencion", s.requireAuth(s.checkOrigin(s.handleConvencion)))
	mux.HandleFunc("GET /meses/{mes}/contabilidad", s.requireAuth(s.handleContabilidad))
	mux.HandleFunc("GET /meses/{mes}/contabilidad/excel", s.requireAuth(s.handleContabilidadExcel))
	mux.HandleFunc("POST /meses/{mes}/contabilidad/apertura", s.requireAuth(s.checkOrigin(s.handleApertura)))
	mux.HandleFunc("GET /meses/{mes}/asientos", s.requireAuth(s.handleAsientos))
	mux.HandleFunc("POST /meses/{mes}/asientos", s.requireAuth(s.checkOrigin(s.handleAsientoPost)))
	mux.HandleFunc("GET /meses/{mes}/asientos/{id}/anular", s.requireAuth(s.handleAnularAsiento))
	mux.HandleFunc("POST /meses/{mes}/asientos/{id}/anular", s.requireAuth(s.checkOrigin(s.handleAnularAsientoPost)))
	mux.HandleFunc("GET /meses/{mes}/cierre", s.requireAuth(s.handleCierre))
	mux.HandleFunc("POST /meses/{mes}/cierre", s.requireAuth(s.checkOrigin(s.handleCierrePost)))
	mux.HandleFunc("POST /meses/{mes}/cierre/reabrir", s.requireAuth(s.checkOrigin(s.handleCierreReabrirPost)))
	mux.HandleFunc("POST /meses/{mes}/cambios", s.requireAuth(s.checkOrigin(s.handleCambioPost)))
	mux.HandleFunc("POST /meses/{mes}/cambios/{id}/anular", s.requireAuth(s.checkOrigin(s.handleCambioAnularPost)))
	mux.HandleFunc("GET /meses/{mes}/envios", s.requireAuth(s.handleEnvios))
	mux.HandleFunc("GET /meses/{mes}/matriz", s.requireAuth(s.handleMatriz))
	mux.HandleFunc("GET /meses/{mes}/matriz/excel", s.requireAuth(s.handleMatrizExcel))
	mux.HandleFunc("POST /meses/{mes}/envios/{nivel}/revisar", s.requireAuth(s.checkOrigin(s.handleEnviosRevisar)))
	mux.HandleFunc("POST /meses/{mes}/envios/{nivel}/pagar", s.requireAuth(s.checkOrigin(s.handleEnviosPagar)))
	mux.HandleFunc("GET /importar", s.requireAuth(s.handleImportar))
	mux.HandleFunc("POST /importar", s.requireAuth(s.checkOrigin(s.handleImportarPost)))
	mux.HandleFunc("POST /importar/confirmar", s.requireAuth(s.checkOrigin(s.handleImportarConfirmar)))
	mux.HandleFunc("GET /panel", s.requireAuth(s.handlePanel))
	mux.HandleFunc("GET /pastores", s.requireAuth(s.handleRecord))
	mux.HandleFunc("GET /pastores/excel", s.requireAuth(s.handleRecordExcel))
	mux.HandleFunc("GET /plantillas/reportes.xlsx", s.requireAuth(s.handlePlantillaReportes))
	mux.HandleFunc("GET /plantillas/contabilidad.xlsx", s.requireAuth(s.handlePlantillaAsientos))
	mux.HandleFunc("POST /meses/{mes}/asientos/importar", s.requireAuth(s.checkOrigin(s.handleAsientosImportar)))
	mux.HandleFunc("GET /actualizaciones", s.requireAuth(s.handleActualizaciones))
	mux.HandleFunc("POST /actualizaciones/buscar", s.requireAuth(s.checkOrigin(s.handleActualizacionesBuscar)))
	mux.HandleFunc("POST /actualizaciones/instalar", s.requireAuth(s.checkOrigin(s.handleActualizacionesInstalar)))
	mux.HandleFunc("GET /copias", s.requireSession(s.handleCopias))
	mux.HandleFunc("POST /copias/restaurar", s.requireSession(s.checkOrigin(s.handleCopiasRestaurar)))
	mux.HandleFunc("GET /salir", s.requireSession(s.handleSalir))
	mux.HandleFunc("POST /salir", s.requireSession(s.checkOrigin(s.handleSalirPost)))
	mux.HandleFunc("GET /salir/hecho", s.handleSalida)
	mux.HandleFunc("/", s.handleNotFound)

	s.server = &http.Server{Handler: s.middleware(mux)}

	return s, nil
}

// Start empieza a escuchar en 127.0.0.1 (nunca en otra interfaz) y sirve en segundo plano.
// Con Port 0 el sistema elige un puerto libre al azar.
func (s *Server) Start() error {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.cfg.Port))
	if err != nil {
		return err
	}

	s.listener = listener

	go func() { _ = s.server.Serve(listener) }()

	return nil
}

// Handler devuelve el handler completo, para probar el servidor con httptest.
func (s *Server) Handler() http.Handler { return s.server.Handler }

// URL es la dirección base del servidor.
func (s *Server) URL() string {
	if s.listener == nil {
		return ""
	}

	return "http://" + s.listener.Addr().String()
}

// EntryURL es la dirección que se abre en el navegador, con el código de acceso.
func (s *Server) EntryURL() string { return s.URL() + "/?codigo=" + s.code }

// Code es el código de acceso.
func (s *Server) Code() string { return s.code }

// OpenBrowser abre la dirección de acceso en el navegador predeterminado del sistema.
func (s *Server) OpenBrowser() error {
	url := s.EntryURL()
	if s.cfg.OpenURL != nil {
		return s.cfg.OpenURL(url)
	}

	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}

	return cmd.Start()
}

// Wait bloquea hasta que llega una señal de cierre (Ctrl+C o SIGTERM) o se pide el cierre
// ordenado con RequestShutdown (botón "Salir de SAFIPUV"), y cierra el servidor
// ordenadamente, esperando a que terminen las peticiones en curso.
func (s *Server) Wait() error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case <-stop:
	case <-s.shutdownCh:
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return s.server.Shutdown(ctx)
}

// RequestShutdown pide el cierre ordenado del servidor. Lo usa el handler POST /salir: tras
// enviar la página de confirmación, Wait() regresa, se ejecuta Shutdown y el proceso termina.
func (s *Server) RequestShutdown() {
	select {
	case <-s.shutdownCh:
	default:
		close(s.shutdownCh)
	}
}

// middleware pone las cabeceras de seguridad en toda respuesta, rechaza hosts ajenos, limita
// el tamaño del cuerpo y registra método, ruta y estado (nunca la query ni datos del tesorero).
func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", "default-src 'self'; base-uri 'self'; form-action 'self'; object-src 'none'; frame-ancestors 'none'")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Cache-Control", "no-store")

		if !allowedHost(r.Host) {
			s.log(r, http.StatusForbidden)
			http.Error(w, "Este servidor solo atiende en 127.0.0.1.", http.StatusForbidden)

			return
		}

		limit := maxBodyBytes
		if r.Method == http.MethodPost && r.URL.Path == "/importar" {
			limit = maxImportBytes
		}

		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		r.Body = http.MaxBytesReader(rec, r.Body, int64(limit))

		next.ServeHTTP(rec, r)
		s.log(r, rec.status)
	})
}

// allowedHost acepta solo los hosts locales: 127.0.0.1 o localhost, con o sin puerto.
func allowedHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}

	host = strings.Trim(host, "[]")

	return host == "127.0.0.1" || host == "localhost"
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// log registra método, ruta y estado: nada más (sin query, sin cédulas, nombres ni montos).
func (s *Server) log(r *http.Request, status int) {
	if s.cfg.Log == nil {
		return
	}

	fmt.Fprintf(s.cfg.Log, "%s %s %d\n", r.Method, r.URL.Path, status)
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}

	return hex.EncodeToString(buf), nil
}

// randomCode genera un código de acceso de ocho dígitos.
func randomCode() (string, error) {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}

	return fmt.Sprintf("%08d", binary.BigEndian.Uint32(buf)%100000000), nil
}
