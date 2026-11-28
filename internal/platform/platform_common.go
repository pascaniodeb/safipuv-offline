// Package platform aísla lo que depende del sistema operativo: dónde guardar los datos del
// usuario, el bloqueo de instancia única, el aviso nativo, el registro rotado y la apertura del
// navegador. Cada sistema operativo provee sus primitivas en platform_<so>.go; este archivo
// contiene la lógica compartida y la API pública.
package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// dbFileName es el nombre del archivo SQLite de datos.
	dbFileName = "safipuv.sqlite"
	// logFileName es el nombre del archivo de registro.
	logFileName = "registro.log"
	// lockFileName es el nombre del archivo de bloqueo de instancia única.
	lockFileName = "safipuv.lock"
	// configFileName recuerda la última ruta de base de datos elegida por el usuario.
	configFileName = "config.json"
	// copiesDirName guarda las copias de seguridad o exportaciones del usuario.
	copiesDirName = "copias"
	// maxLogSize es el tope antes de rotar el registro (1 MB).
	maxLogSize = 1 << 20
)

var (
	// logFile es el descriptor del registro abierto por OpenLog.
	logFile *os.File
	// logMu serializa el acceso al registro y a su rotación.
	logMu sync.Mutex
)

// DataDir devuelve el directorio de datos de usuario de SAFIPUV, creándolo si no existe con
// permisos 0700. En Windows está bajo %LOCALAPPDATA%\SAFIPUV; en otros sistemas bajo
// ~/.local/share/safipuv.
func DataDir() (string, error) {
	dir, err := dataDir()
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("no se pudo crear el directorio de datos %q: %w", dir, err)
	}

	return dir, nil
}

// DbPath devuelve la ruta del archivo SQLite de datos dentro de DataDir.
func DbPath() (string, error) { return subPath(dbFileName) }

// LogPath devuelve la ruta del archivo de registro dentro de DataDir.
func LogPath() (string, error) { return subPath(logFileName) }

// LockPath devuelve la ruta del archivo de bloqueo de instancia única dentro de DataDir.
func LockPath() (string, error) { return subPath(lockFileName) }

// CopiesDir devuelve la ruta del directorio de copias dentro de DataDir.
func CopiesDir() (string, error) { return subPath(copiesDirName) }

// ConfigPath devuelve la ruta del archivo de configuración JSON dentro de DataDir.
func ConfigPath() (string, error) { return subPath(configFileName) }

// subPath une DataDir con un nombre de archivo o directorio.
func subPath(name string) (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// Lock representa el archivo de bloqueo de una instancia en ejecución: guarda el puerto y el PID
// del proceso dueño. El campo path no se exporta porque solo lo usa Unlock.
type Lock struct {
	Port int
	PID  int
	path string
}

// TryLock intenta adquirir el bloqueo de instancia única para el puerto dado.
//
// Si el archivo de bloqueo no existe, se crea y se devuelve el bloqueo. Si ya existe y el proceso
// dueño sigue vivo, se devuelve un error descriptivo. Si el proceso dueño no existe (bloqueo
// huérfano), se reemplaza por el proceso actual.
func TryLock(port int) (*Lock, error) {
	path, err := LockPath()
	if err != nil {
		return nil, err
	}

	pid := os.Getpid()

	// Intento crear el archivo en modo exclusivo: si lo consigo, soy el dueño.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		_, writeErr := fmt.Fprintf(f, "%d %d\n", port, pid)
		closeErr := f.Close()
		if writeErr != nil {
			return nil, fmt.Errorf("no se pudo escribir el bloqueo %q: %w", path, writeErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("no se pudo cerrar el bloqueo %q: %w", path, closeErr)
		}
		return &Lock{Port: port, PID: pid, path: path}, nil
	}

	if !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("no se pudo crear el archivo de bloqueo %q: %w", path, err)
	}

	// Ya existe: leo el dueño registrado.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("no se pudo leer el archivo de bloqueo %q: %w", path, err)
	}

	var oldPort, oldPID int
	_, scanErr := fmt.Sscanf(strings.TrimSpace(string(data)), "%d %d", &oldPort, &oldPID)

	// Si no se puede leer o el proceso ya murió, el bloqueo está huérfano: lo reemplazo.
	if scanErr != nil || oldPID == 0 || !processAlive(oldPID) {
		if writeErr := os.WriteFile(path, []byte(fmt.Sprintf("%d %d\n", port, pid)), 0o600); writeErr != nil {
			return nil, fmt.Errorf("no se pudo reemplazar el bloqueo huérfano %q: %w", path, writeErr)
		}
		return &Lock{Port: port, PID: pid, path: path}, nil
	}

	return nil, fmt.Errorf("ya hay una instancia de SAFIPUV corriendo (puerto %d, PID %d)", oldPort, oldPID)
}

// Unlock borra el archivo de bloqueo de la instancia. Es seguro llamarlo en un Lock nil.
func (l *Lock) Unlock() error {
	if l == nil || l.path == "" {
		return nil
	}

	if err := os.Remove(l.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("no se pudo eliminar el archivo de bloqueo %q: %w", l.path, err)
	}

	return nil
}

// OpenLog abre (o crea) el archivo de registro en modo append, aplicando rotación si supera
// maxLogSize. Devuelve el descriptor para que quien llama lo use como io.Writer (por ejemplo, el
// servidor web).
func OpenLog() (*os.File, error) {
	path, err := LogPath()
	if err != nil {
		return nil, err
	}

	if err := rotateLog(path); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir el registro %q: %w", path, err)
	}

	logMu.Lock()
	logFile = f
	logMu.Unlock()

	return f, nil
}

// Logf escribe una línea en el registro con marca de tiempo y salta de línea. Si el registro aún
// no se abrió con OpenLog, no hace nada.
func Logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()

	if logFile == nil {
		return
	}

	ts := time.Now().Format("2006-01-02 15:04:05")
	msg := ts + " " + fmt.Sprintf(format, args...) + "\n"
	fmt.Fprint(logFile, msg)
	_ = logFile.Sync()
}

// rotateLog renombra registro.log a registro.log.1 cuando supera maxLogSize. Mantiene como máximo
// dos archivos: registro.log y registro.log.1.
func rotateLog(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	if info.Size() < maxLogSize {
		return nil
	}

	backup := path + ".1"

	// Máximo dos rotaciones: descarto el anterior registro.log.1 antes de renombrar.
	if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("no se pudo rotar el registro %q: %w", path, err)
	}

	if err := os.Rename(path, backup); err != nil {
		return fmt.Errorf("no se pudo rotar el registro %q: %w", path, err)
	}

	return nil
}

// OpenBrowser abre url en el navegador predeterminado del sistema.
func OpenBrowser(url string) error {
	return openBrowser(url)
}

// ShowMessageBox muestra un aviso nativo. En Windows usa MessageBoxW; en otros sistemas imprime
// el aviso en el error estándar.
func ShowMessageBox(title, message string) {
	showMessageBox(title, message)
}

// Relaunch arranca otra copia del ejecutable, separada del proceso actual, con variables de entorno extra. La usa la
// actualización: la copia nueva espera a que esta termine y entonces toma el lugar del programa.
func Relaunch(exe string, extraEnv ...string) error {
	return relaunch(exe, extraEnv)
}
