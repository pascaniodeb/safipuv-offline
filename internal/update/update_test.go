package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGitHub sirve una Release firmada. Cada campo permite estropear una pieza para probar el rechazo.
type fakeGitHub struct {
	tag          string
	exe          []byte
	zipEntries   map[string][]byte // si es nil: solo safipuv.exe
	tamperZip    bool
	badKey       bool // firma con otra llave
	dropSigAsset bool
	sumsExtra    string
	prerelease   bool
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func makeZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()

	var buffer bytes.Buffer

	writer := zip.NewWriter(&buffer)
	for name, data := range entries {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}

		_, _ = file.Write(data)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

func (f fakeGitHub) start(t *testing.T) (*Client, ed25519.PublicKey) {
	t.Helper()

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	signer := private
	if f.badKey {
		_, signer, _ = ed25519.GenerateKey(rand.Reader)
	}

	entries := f.zipEntries
	if entries == nil {
		entries = map[string][]byte{ExeName: f.exe}
	}

	archive := makeZip(t, entries)
	sums := fmt.Sprintf("%s  %s\n%s  %s.zip\n%s", hashOf(f.exe), ExeName, hashOf(archive), f.tag, f.sumsExtra)

	if f.tamperZip {
		archive = append(archive, []byte("manipulado")...)
	}

	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(signer, []byte(sums)))

	mux := http.NewServeMux()

	var server *httptest.Server

	mux.HandleFunc("/repos/"+Repository+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		assets := []map[string]string{
			{"name": f.tag + ".zip", "browser_download_url": server.URL + "/dl/zip"},
			{"name": "SHA256SUMS.txt", "browser_download_url": server.URL + "/dl/sums"},
		}
		if !f.dropSigAsset {
			assets = append(assets, map[string]string{"name": "SHA256SUMS.txt.sig", "browser_download_url": server.URL + "/dl/sig"})
		}

		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": f.tag, "body": "Notas de prueba", "prerelease": f.prerelease, "assets": assets})
	})
	mux.HandleFunc("/dl/zip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive) })
	mux.HandleFunc("/dl/sums", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(sums)) })
	mux.HandleFunc("/dl/sig", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(signature)) })

	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return &Client{APIBase: server.URL, PublicKey: public, AllowInsecure: true}, public
}

func TestBuildNumber(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
		ok   bool
	}{{"safipuv-005", 5, true}, {"safipuv-1200", 1200, true}, {"dev", 0, false}, {"safipuv-5", 0, false}, {"v1.2.3", 0, false}, {"safipuv-005; rm", 0, false}} {
		if got, ok := BuildNumber(c.in); got != c.want || ok != c.ok {
			t.Errorf("BuildNumber(%q) = %d, %v", c.in, got, ok)
		}
	}
}

func TestActualizacionCompletaVerificaFirmaYHashes(t *testing.T) {
	exe := []byte("MZ nuevo ejecutable de prueba")
	client, _ := fakeGitHub{tag: "safipuv-007", exe: exe}.start(t)

	release, err := client.Latest(context.Background())
	if err != nil || release.Tag != "safipuv-007" || release.Number != 7 || release.Notes != "Notas de prueba" {
		t.Fatalf("Latest: %+v %v", release, err)
	}

	if newer, err := Newer("safipuv-005", release); err != nil || !newer {
		t.Fatalf("007 debía ser más nueva que 005: %v %v", newer, err)
	}

	got, err := client.Fetch(context.Background(), "safipuv-005", release)
	if err != nil || !bytes.Equal(got, exe) {
		t.Fatalf("Fetch: %v", err)
	}
}

func TestSeRechazaLoQueNoEstaFirmadoONoCoincide(t *testing.T) {
	exe := []byte("MZ ejecutable")

	for _, c := range []struct {
		name string
		fake fakeGitHub
		want error
	}{
		{"firmado con otra llave", fakeGitHub{tag: "safipuv-007", exe: exe, badKey: true}, ErrBadSignature},
		{"zip manipulado", fakeGitHub{tag: "safipuv-007", exe: exe, tamperZip: true}, ErrBadChecksum},
		{"falta la firma", fakeGitHub{tag: "safipuv-007", exe: exe, dropSigAsset: true}, ErrBadRelease},
		{"el zip no trae el ejecutable", fakeGitHub{tag: "safipuv-007", exe: exe, zipEntries: map[string][]byte{"otro.exe": exe}}, ErrBadArchive},
		{"entrada con ruta hacia afuera", fakeGitHub{tag: "safipuv-007", exe: exe, zipEntries: map[string][]byte{"../" + ExeName: exe}}, ErrBadArchive},
		{"el exe del zip no es el de las huellas", fakeGitHub{tag: "safipuv-007", exe: exe, zipEntries: map[string][]byte{ExeName: []byte("otro contenido")}}, ErrBadChecksum},
	} {
		client, _ := c.fake.start(t)

		release, err := client.Latest(context.Background())
		if err != nil {
			t.Fatalf("%s: Latest: %v", c.name, err)
		}

		if _, err := client.Fetch(context.Background(), "safipuv-005", release); !errors.Is(err, c.want) {
			t.Errorf("%s: esperaba %v y fue %v", c.name, c.want, err)
		}
	}
}

func TestNoSeInstalaUnaVersionIgualAnteriorODeDesarrollo(t *testing.T) {
	client, _ := fakeGitHub{tag: "safipuv-005", exe: []byte("MZ")}.start(t)

	release, err := client.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	for _, current := range []string{"safipuv-005", "safipuv-009"} {
		if _, err := client.Fetch(context.Background(), current, release); !errors.Is(err, ErrNotNewer) {
			t.Errorf("con %s instalada no debía bajarse la 005: %v", current, err)
		}
	}

	if _, err := client.Fetch(context.Background(), "dev", release); !errors.Is(err, ErrDevelopment) {
		t.Errorf("una versión de desarrollo no se actualiza: %v", err)
	}
}

func TestLatestIgnoraPreliminaresYEtiquetasRaras(t *testing.T) {
	client, _ := fakeGitHub{tag: "safipuv-007", exe: []byte("MZ"), prerelease: true}.start(t)
	if _, err := client.Latest(context.Background()); !errors.Is(err, ErrBadRelease) {
		t.Errorf("una versión preliminar no debía aceptarse: %v", err)
	}

	client, _ = fakeGitHub{tag: "v1.0; calc", exe: []byte("MZ")}.start(t)
	if _, err := client.Latest(context.Background()); !errors.Is(err, ErrBadRelease) {
		t.Errorf("una etiqueta ajena al formato no debía aceptarse: %v", err)
	}
}

func TestSoloSeAdmitenDireccionesDeGitHubPorHTTPS(t *testing.T) {
	client := &Client{}

	for _, bad := range []string{"http://api.github.com/x", "https://evil.example/x", "https://github.com.evil.example/x", "https://user:pass@github.com/x", "ftp://github.com/x", "https://notgithub.com/x"} {
		if err := client.checkURL(bad); !errors.Is(err, ErrNotAllowedURL) {
			t.Errorf("%q no debía permitirse", bad)
		}
	}

	for _, good := range []string{"https://api.github.com/repos/x", "https://github.com/a/b/releases/download/t/f", "https://objects.githubusercontent.com/x", "https://release-assets.githubusercontent.com/x"} {
		if err := client.checkURL(good); err != nil {
			t.Errorf("%q debía permitirse: %v", good, err)
		}
	}
}

func TestSinConexionDaErrorClaro(t *testing.T) {
	client := &Client{APIBase: "http://127.0.0.1:1", AllowInsecure: true}

	if _, err := client.Latest(context.Background()); !errors.Is(err, ErrOffline) {
		t.Fatalf("sin conexión debía ser ErrOffline: %v", err)
	}
}

func TestInstallReemplazaYDejaElAnteriorComoOld(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "safipuv.exe")

	if err := os.WriteFile(exe, []byte("viejo"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := Install(exe, []byte("nuevo")); err != nil {
		t.Fatal(err)
	}

	if got, _ := os.ReadFile(exe); string(got) != "nuevo" {
		t.Fatalf("el ejecutable debía ser el nuevo: %q", got)
	}

	if got, _ := os.ReadFile(exe + ".old"); string(got) != "viejo" {
		t.Fatalf("el anterior debía quedar como .old: %q", got)
	}

	CleanOld(exe)

	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Error("CleanOld debía borrar el .old")
	}
}

func TestInstallSinPermisoDejaTodoComoEstaba(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "safipuv.exe")

	if err := os.WriteFile(exe, []byte("viejo"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Un directorio con el nombre del .new impide escribir la nueva versión.
	if err := os.Mkdir(exe+".new", 0o755); err != nil {
		t.Fatal(err)
	}

	if err := Install(exe, []byte("nuevo")); err == nil {
		t.Fatal("debía fallar")
	}

	if got, _ := os.ReadFile(exe); string(got) != "viejo" {
		t.Fatalf("tras un fallo el ejecutable debía seguir intacto: %q", got)
	}
}

func TestLaLlaveIncluidaEnElProgramaEsValida(t *testing.T) {
	if _, err := ParsePublicKey(publicKeyText); err != nil {
		t.Fatalf("publickey.txt no es una llave ed25519 válida: %v", err)
	}

	if strings.TrimSpace(publicKeyText) == "" {
		t.Fatal("falta la llave pública")
	}
}
