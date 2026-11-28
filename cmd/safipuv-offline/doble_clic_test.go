package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNormalizeArgsSinArgumentosEsServe(t *testing.T) {
	if got := normalizeArgs(nil); !reflect.DeepEqual(got, []string{"serve"}) {
		t.Fatalf("sin argumentos debe ser serve, fue %v", got)
	}

	if got := normalizeArgs([]string{"months", "-db", "x"}); got[0] != "months" {
		t.Fatalf("un comando explícito no debe cambiar, fue %v", got)
	}
}

// Simula el doble clic: el ejecutable sin argumentos debe arrancar el servidor y registrar el inicio.
// Esto es lo que falló en la primera prueba en Windows 11.
func TestEjecutableSinArgumentosArrancaElServidor(t *testing.T) {
	if testing.Short() {
		t.Skip("compila el ejecutable")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "safipuv")

	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("no compila: %v\n%s", err, out)
	}

	datos := filepath.Join(dir, "home")
	cmd := exec.Command(bin) // sin argumentos
	cmd.Env = append(os.Environ(), "HOME="+datos, "LOCALAPPDATA="+datos, "XDG_DATA_HOME="+datos, "SAFIPUV_NO_BROWSER=1")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	lineas := make(chan string, 1)

	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "está abierto en http://127.0.0.1:") {
				lineas <- sc.Text()
				return
			}
		}
	}()

	select {
	case <-lineas:
	case <-time.After(20 * time.Second):
		t.Fatal("sin argumentos el programa no arrancó el servidor")
	}
}
