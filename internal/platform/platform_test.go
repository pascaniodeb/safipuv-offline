//go:build !windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDataDirPathYCreacion(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir(): %v", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("os.UserHomeDir(): %v", err)
	}

	want := filepath.Join(home, ".local", "share", "safipuv")
	if dir != want {
		t.Errorf("DataDir() = %q, quiere %q", dir, want)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("el directorio de datos no existe: %v", err)
	}
	if !info.IsDir() {
		t.Error("DataDir no es un directorio")
	}
	if info.Mode().Perm()&0o700 != 0o700 {
		t.Errorf("permisos %v, quiere al menos 0700", info.Mode().Perm())
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })
}

func TestRutasQuedanDentroDeDataDir(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir(): %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	cases := map[string]string{
		"DbPath":     dbFileName,
		"LogPath":    logFileName,
		"LockPath":   lockFileName,
		"CopiesDir":  copiesDirName,
		"ConfigPath": configFileName,
	}

	fns := map[string]func() (string, error){
		"DbPath":     DbPath,
		"LogPath":    LogPath,
		"LockPath":   LockPath,
		"CopiesDir":  CopiesDir,
		"ConfigPath": ConfigPath,
	}

	for name, fn := range fns {
		p, err := fn()
		if err != nil {
			t.Errorf("%s(): %v", name, err)
			continue
		}
		if !strings.HasPrefix(p, dir+string(os.PathSeparator)) {
			t.Errorf("%s() = %q no está bajo %q", name, p, dir)
		}
		if filepath.Base(p) != cases[name] {
			t.Errorf("%s() = %q, nombre base quiere %q", name, p, cases[name])
		}
	}
}

func TestTryLockCreaYLibera(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir(): %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	port := 19650
	lock, err := TryLock(port)
	if err != nil {
		t.Fatalf("TryLock(%d): %v", port, err)
	}
	if lock.Port != port {
		t.Errorf("Port = %d, quiere %d", lock.Port, port)
	}
	if lock.PID != os.Getpid() {
		t.Errorf("PID = %d, quiere %d", lock.PID, os.Getpid())
	}

	lockPath := filepath.Join(dir, lockFileName)
	if _, err := os.Stat(lockPath); err != nil {
		t.Errorf("el archivo de bloqueo no existe: %v", err)
	}

	if err := lock.Unlock(); err != nil {
		t.Fatalf("Unlock(): %v", err)
	}

	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Errorf("después de Unlock el archivo de bloqueo debería haberse borrado: %v", err)
	}
}

func TestTryLockRechazaProcesoVivo(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir(): %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	lockPath := filepath.Join(dir, lockFileName)
	// Escribo un bloqueo cuyo dueño es el proceso actual (vive).
	if err := os.WriteFile(lockPath, []byte(fmt.Sprintf("%d %d\n", 12345, os.Getpid())), 0o600); err != nil {
		t.Fatalf("no se pudo escribir el bloqueo de prueba: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(lockPath) })

	_, err = TryLock(9999)
	if err == nil {
		t.Error("TryLock debería fallar porque el proceso dueño vive")
	}
	if !strings.Contains(err.Error(), "ya hay una instancia") {
		t.Errorf("error inesperado: %v", err)
	}
}

func TestTryLockReemplazaHuérfano(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir(): %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	lockPath := filepath.Join(dir, lockFileName)

	const orphanPID = 999999 // muy por encima del máximo de PID habitual
	if err := os.WriteFile(lockPath, []byte(fmt.Sprintf("%d %d\n", 5555, orphanPID)), 0o600); err != nil {
		t.Fatalf("no se pudo escribir el bloqueo huérfano: %v", err)
	}

	lock, err := TryLock(8080)
	if err != nil {
		t.Fatalf("TryLock debería reemplazar el huérfano: %v", err)
	}
	if lock.PID == orphanPID {
		t.Error("el PID del bloqueo debería ser el del proceso actual")
	}

	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("no se pudo leer el bloqueo: %v", err)
	}

	var gotPort, gotPID int
	fmt.Sscanf(string(data), "%d %d", &gotPort, &gotPID)
	if gotPort != 8080 || gotPID != os.Getpid() {
		t.Errorf("contenido del bloqueo = %q, quiere puerto 8080 y PID %d", string(data), os.Getpid())
	}

	_ = lock.Unlock()
}

func TestProcessAlive(t *testing.T) {
	if processAlive(999999) {
		t.Error("processAlive(999999) debería ser falso")
	}
	if !processAlive(os.Getpid()) {
		t.Error("processAlive(os.Getpid()) debería ser verdadero")
	}
}

func TestRotacionDeLog(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir(): %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	logPath := filepath.Join(dir, logFileName)
	backup := logPath + ".1"

	// Escribo un registro mayor que 1 MB para forzar rotación.
	big := strings.Repeat("x", 1024*1024) + "\n"
	if err := os.WriteFile(logPath, []byte(big), 0o600); err != nil {
		t.Fatalf("no se pudo escribir el registro de prueba: %v", err)
	}

	if err := rotateLog(logPath); err != nil {
		t.Fatalf("rotateLog(): %v", err)
	}

	if _, err := os.Stat(logPath); err == nil {
		t.Error("tras rotar, registro.log no debería existir")
	}
	if _, err := os.Stat(backup); err != nil {
		t.Errorf("debería existir registro.log.1: %v", err)
	}

	// Abro de nuevo: debe crear uno nuevo vacío.
	f, err := OpenLog()
	if err != nil {
		t.Fatalf("OpenLog(): %v", err)
	}
	f.Close()

	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("registro.log no se recreó: %v", err)
	}
	if info.Size() != 0 {
		t.Errorf("el registro nuevo debería estar vacío, tiene %d bytes", info.Size())
	}
}

func TestLogfEscribeMarcaYMensaje(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir(): %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	f, err := OpenLog()
	if err != nil {
		t.Fatalf("OpenLog(): %v", err)
	}
	defer f.Close()

	Logf("conexión desde %s", "127.0.0.1")
	Logf("sin argumentos")

	data, err := os.ReadFile(filepath.Join(dir, logFileName))
	if err != nil {
		t.Fatalf("no se pudo leer el registro: %v", err)
	}

	text := string(data)
	if !strings.Contains(text, "127.0.0.1") {
		t.Error("Logf no escribió el mensaje con argumentos")
	}
	if !strings.Contains(text, "sin argumentos") {
		t.Error("Logf no escribió el segundo mensaje")
	}

	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 2 {
		t.Errorf("se esperaban 2 líneas, obtuvo %d", len(lines))
	}

	ts := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} `)
	for i, line := range lines {
		if !ts.MatchString(line) {
			t.Errorf("línea %d no empieza con marca de tiempo: %q", i, line)
		}
	}
}
