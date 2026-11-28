//go:build !windows

// Package platform (otro SO): rutas bajo ~/.local/share/safipuv, bloqueo con kill(pid, 0),
// aviso por error estándar y navegador con open (macOS) o xdg-open (Linux).
package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
)

// dataDir devuelve ~/.local/share/safipuv, siguiendo la convención XDG de datos de usuario.
func dataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("no se pudo determinar el directorio personal: %w", err)
	}
	return filepath.Join(home, ".local", "share", "safipuv"), nil
}

// processAlive informa si el proceso con el PID dado sigue vivo enviándole una señal nula.
func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// openBrowser abre la URL con open en macOS o xdg-open en Linux.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

// showMessageBox imprime el aviso en el error estándar como fallback en sistemas sin GUI nativa.
func showMessageBox(title, message string) {
	fmt.Fprintf(os.Stderr, "AVISO de SAFIPUV: %s: %s\n", title, message)
}

// relaunch arranca el ejecutable en una sesión aparte, para que sobreviva a este proceso.
func relaunch(exe string, extraEnv []string) error {
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	return cmd.Start()
}
