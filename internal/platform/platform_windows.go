//go:build windows

// Package platform (Windows): rutas bajo %LOCALAPPDATA%, bloqueo con OpenProcess, aviso con
// MessageBoxW vía syscall (sin cgo) y navegador con rundll32.
package platform

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// processQueryLimitedInformation es el derecho de acceso para consultar si un proceso vive sin
// necesidad de privilegios elevados.
const processQueryLimitedInformation = 0x1000

// dataDir devuelve %LOCALAPPDATA%\SAFIPUV. Si LOCALAPPDATA no está definido, cae a
// %USERPROFILE%\AppData\Local\SAFIPUV.
func dataDir() (string, error) {
	dir := os.Getenv("LOCALAPPDATA")

	if dir == "" {
		dir = os.Getenv("USERPROFILE")
		if dir == "" {
			return "", errors.New("no se pudo determinar LOCALAPPDATA ni USERPROFILE")
		}
		dir = filepath.Join(dir, "AppData", "Local")
	}

	return filepath.Join(dir, "SAFIPUV"), nil
}

// processAlive informa si el proceso con el PID dado sigue vivo abriéndolo con OpenProcess.
func processAlive(pid int) bool {
	handle, err := windows.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	windows.CloseHandle(handle)
	return true
}

// openBrowser abre la URL con rundll32 y url.dll,FileProtocolHandler (el manejador de protocolo de
// archivo de Windows).
func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// showMessageBox muestra MessageBoxW vía syscall sobre user32.dll, sin cgo. Funciona con
// -ldflags "-H=windowsgui" (sin consola). Es mejor esfuerzo: si no se pueden codificar los textos,
// no se muestra nada.
func showMessageBox(title, message string) {
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	messagePtr, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return
	}

	// user32.MessageBoxW(hWnd = NULL, lpText, lpCaption, uType = MB_OK).
	user32 := syscall.NewLazyDLL("user32.dll")
	procMsgBox := user32.NewProc("MessageBoxW")
	procMsgBox.Call(
		0,
		uintptr(unsafe.Pointer(messagePtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		0,
	)
}

// relaunch arranca el ejecutable separado de este proceso y sin ventana de consola.
func relaunch(exe string, extraEnv []string) error {
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x00000008 | 0x00000200, // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	}

	return cmd.Start()
}
