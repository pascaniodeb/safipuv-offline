package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type proceso struct {
	cmd    *exec.Cmd
	salida chan string
}

func arrancar(t *testing.T, bin, datos string, port int, extraEnv ...string) *proceso {
	t.Helper()

	cmd := exec.Command(bin, "serve", "-port", fmt.Sprint(port))
	cmd.Env = append(os.Environ(), "HOME="+datos, "LOCALAPPDATA="+datos, "XDG_DATA_HOME="+datos, "SAFIPUV_NO_BROWSER=1")
	cmd.Env = append(cmd.Env, extraEnv...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	p := &proceso{cmd: cmd, salida: make(chan string, 8)}

	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			p.salida <- sc.Text()
		}
		close(p.salida)
	}()

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	return p
}

// esperaAbierto dice si el proceso llega a imprimir que su servidor está abierto antes del plazo.
func (p *proceso) esperaAbierto(plazo time.Duration) bool {
	limite := time.After(plazo)

	for {
		select {
		case linea, ok := <-p.salida:
			if !ok {
				return false
			}

			if strings.Contains(linea, "está abierto en http://127.0.0.1:") {
				return true
			}
		case <-limite:
			return false
		}
	}
}

// Tras una actualización la copia nueva nace con SAFIPUV_REINICIO mientras la vieja todavía se cierra: debe esperar
// su turno en vez de darse por «ya abierta», y tomar el lugar en cuanto la vieja termina.
func TestLaCopiaNuevaEsperaAQueTermineLaViejaYTomaSuLugar(t *testing.T) {
	if testing.Short() {
		t.Skip("compila el ejecutable")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "safipuv")

	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("no compila: %v\n%s", err, out)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	datos := filepath.Join(dir, "datos")

	vieja := arrancar(t, bin, datos, port)
	if !vieja.esperaAbierto(20 * time.Second) {
		t.Fatal("la copia vieja no arrancó")
	}

	nueva := arrancar(t, bin, datos, port, "SAFIPUV_REINICIO=1")
	if nueva.esperaAbierto(2 * time.Second) {
		t.Fatal("la copia nueva no debía abrirse mientras la vieja sigue corriendo")
	}

	if err := nueva.cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("la copia nueva debía seguir esperando, no terminar: %v", err)
	}

	// La vieja se cierra (como tras «Actualizando»): la nueva toma su lugar.
	if err := vieja.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	if !nueva.esperaAbierto(20 * time.Second) {
		t.Fatal("la copia nueva no tomó el lugar de la vieja")
	}
}
