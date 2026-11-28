// Package update busca, descarga, verifica e instala nuevas versiones de SAFIPUV desde las Releases públicas de
// GitHub. Nada se instala sin comprobar una firma ed25519 hecha con la llave privada del dueño (la pública va dentro
// del programa) y el hash de cada archivo: aunque alguien tomara el control del repositorio, no podría colar un
// ejecutable que el programa aceptara. Solo sale a internet cuando el tesorero lo pide.
package update

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed publickey.txt
var publicKeyText string

const (
	// Repository es el repositorio público de donde salen las versiones.
	Repository = "pascaniodeb/safipuv-offline"

	// ExeName es el ejecutable dentro del zip.
	ExeName = "safipuv.exe"

	maxMetadata = 1 << 20   // 1 MB: la respuesta de la API y los archivos de hashes
	maxDownload = 100 << 20 // 100 MB: el zip
	maxExe      = 100 << 20 // 100 MB: el ejecutable ya descomprimido
)

// Errores que la interfaz traduce a un mensaje claro.
var (
	ErrOffline       = errors.New("no se pudo conectar con GitHub")
	ErrNoRelease     = errors.New("no hay ninguna versión publicada")
	ErrBadRelease    = errors.New("la versión publicada no es válida")
	ErrNotNewer      = errors.New("esa versión no es más nueva que la instalada")
	ErrBadSignature  = errors.New("la firma de la versión no es válida")
	ErrBadChecksum   = errors.New("el archivo descargado no coincide con su huella")
	ErrBadArchive    = errors.New("el archivo descargado no tiene el contenido esperado")
	ErrDevelopment   = errors.New("esta es una versión de desarrollo: no se actualiza sola")
	ErrNotAllowedURL = errors.New("dirección de descarga no permitida")
)

var tagShape = regexp.MustCompile(`^safipuv-([0-9]{3,6})$`)

// Release es una versión publicada.
type Release struct {
	Tag    string // safipuv-006
	Number int    // 6
	Notes  string
	assets map[string]string // nombre → dirección de descarga
}

// Client habla con GitHub. Los campos vacíos usan los valores reales; las pruebas inyectan los suyos.
type Client struct {
	HTTP      *http.Client
	APIBase   string            // https://api.github.com
	PublicKey ed25519.PublicKey // vacía: la incluida en el programa
	// AllowInsecure admite direcciones http y de cualquier servidor, solo para pruebas.
	AllowInsecure bool
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}

	client := &http.Client{Timeout: 5 * time.Minute}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("demasiadas redirecciones")
		}

		return c.checkURL(req.URL.String())
	}

	return client
}

func (c *Client) apiBase() string {
	if c.APIBase != "" {
		return strings.TrimRight(c.APIBase, "/")
	}

	return "https://api.github.com"
}

func (c *Client) publicKey() (ed25519.PublicKey, error) {
	if len(c.PublicKey) == ed25519.PublicKeySize {
		return c.PublicKey, nil
	}

	return ParsePublicKey(publicKeyText)
}

// ParsePublicKey lee una llave pública ed25519 en base64.
func ParsePublicKey(text string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("la llave pública incluida en el programa no es válida")
	}

	return ed25519.PublicKey(raw), nil
}

// checkURL solo admite https hacia GitHub (y sus redes de descarga), nunca hacia otro lado.
func (c *Client) checkURL(raw string) error {
	if c.AllowInsecure {
		return nil
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return ErrNotAllowedURL
	}

	host := strings.ToLower(parsed.Hostname())
	for _, ok := range []string{"github.com", "githubusercontent.com"} {
		if host == ok || strings.HasSuffix(host, "."+ok) {
			return nil
		}
	}

	return ErrNotAllowedURL
}

// get descarga hasta limit bytes; falla si hay más.
func (c *Client) get(ctx context.Context, raw string, limit int64) ([]byte, error) {
	if err := c.checkURL(raw); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "safipuv-offline")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNoRelease
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: respuesta %d", ErrOffline, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}

	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: archivo demasiado grande", ErrBadRelease)
	}

	return data, nil
}

// BuildNumber saca el número de una versión: «safipuv-005» → 5. Una versión de desarrollo («dev») da 0 y false.
func BuildNumber(version string) (int, bool) {
	match := tagShape.FindStringSubmatch(version)
	if match == nil {
		return 0, false
	}

	number, err := strconv.Atoi(match[1])

	return number, err == nil
}

type apiRelease struct {
	TagName string `json:"tag_name"`
	Body    string `json:"body"`
	Draft   bool   `json:"draft"`
	Pre     bool   `json:"prerelease"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// Latest consulta la última versión publicada (no borradores ni preliminares).
func (c *Client) Latest(ctx context.Context) (Release, error) {
	data, err := c.get(ctx, c.apiBase()+"/repos/"+Repository+"/releases/latest", maxMetadata)
	if err != nil {
		return Release{}, err
	}

	var raw apiRelease
	if err := json.Unmarshal(data, &raw); err != nil || raw.Draft || raw.Pre {
		return Release{}, ErrBadRelease
	}

	number, ok := BuildNumber(raw.TagName)
	if !ok {
		return Release{}, fmt.Errorf("%w: etiqueta %q", ErrBadRelease, raw.TagName)
	}

	release := Release{Tag: raw.TagName, Number: number, Notes: strings.TrimSpace(raw.Body), assets: map[string]string{}}
	for _, asset := range raw.Assets {
		release.assets[asset.Name] = asset.URL
	}

	return release, nil
}

// Newer dice si la versión publicada es más nueva que la instalada. Una instalación de desarrollo no se actualiza.
func Newer(current string, release Release) (bool, error) {
	installed, ok := BuildNumber(current)
	if !ok {
		return false, ErrDevelopment
	}

	return release.Number > installed, nil
}

// Fetch descarga la versión, comprueba la firma y los hashes y devuelve el ejecutable listo para instalar.
func (c *Client) Fetch(ctx context.Context, current string, release Release) ([]byte, error) {
	newer, err := Newer(current, release)
	if err != nil {
		return nil, err
	}

	if !newer {
		return nil, ErrNotNewer
	}

	zipName := release.Tag + ".zip"

	urls := map[string]string{}
	for _, name := range []string{zipName, "SHA256SUMS.txt", "SHA256SUMS.txt.sig"} {
		address, ok := release.assets[name]
		if !ok {
			return nil, fmt.Errorf("%w: falta %s", ErrBadRelease, name)
		}

		urls[name] = address
	}

	sums, err := c.get(ctx, urls["SHA256SUMS.txt"], maxMetadata)
	if err != nil {
		return nil, err
	}

	signature, err := c.get(ctx, urls["SHA256SUMS.txt.sig"], maxMetadata)
	if err != nil {
		return nil, err
	}

	key, err := c.publicKey()
	if err != nil {
		return nil, err
	}

	if err := VerifySignature(key, sums, signature); err != nil {
		return nil, err
	}

	hashes, err := ParseSums(sums)
	if err != nil {
		return nil, err
	}

	archive, err := c.get(ctx, urls[zipName], maxDownload)
	if err != nil {
		return nil, err
	}

	if err := checkHash(hashes, zipName, archive); err != nil {
		return nil, err
	}

	exe, err := ExtractExe(archive)
	if err != nil {
		return nil, err
	}

	// El ejecutable también tiene su huella firmada.
	if err := checkHash(hashes, ExeName, exe); err != nil {
		return nil, err
	}

	return exe, nil
}

// VerifySignature comprueba la firma ed25519 (en base64) de un mensaje.
func VerifySignature(key ed25519.PublicKey, message, signature []byte) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil || len(raw) != ed25519.SignatureSize || !ed25519.Verify(key, message, raw) {
		return ErrBadSignature
	}

	return nil
}

// ParseSums lee un SHA256SUMS.txt («huella  nombre» por línea).
func ParseSums(data []byte) (map[string]string, error) {
	hashes := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))

	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}

		if len(fields) != 2 || len(fields[0]) != 64 {
			return nil, fmt.Errorf("%w: línea de huellas inválida", ErrBadRelease)
		}

		if _, err := hex.DecodeString(fields[0]); err != nil {
			return nil, fmt.Errorf("%w: huella inválida", ErrBadRelease)
		}

		hashes[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
	}

	return hashes, scanner.Err()
}

func checkHash(hashes map[string]string, name string, data []byte) error {
	want, ok := hashes[name]
	if !ok {
		return fmt.Errorf("%w: %s no figura en las huellas", ErrBadChecksum, name)
	}

	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return ErrBadChecksum
	}

	return nil
}

// ExtractExe saca del zip únicamente el ejecutable, con tope de tamaño; ignora cualquier otra entrada.
func ExtractExe(archive []byte) ([]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, ErrBadArchive
	}

	for _, file := range reader.File {
		if file.Name != ExeName {
			continue
		}

		if file.UncompressedSize64 > maxExe {
			return nil, ErrBadArchive
		}

		stream, err := file.Open()
		if err != nil {
			return nil, ErrBadArchive
		}

		defer func() { _ = stream.Close() }()

		data, err := io.ReadAll(io.LimitReader(stream, maxExe+1))
		if err != nil || int64(len(data)) > maxExe || len(data) == 0 {
			return nil, ErrBadArchive
		}

		return data, nil
	}

	return nil, ErrBadArchive
}

// Install reemplaza el ejecutable en uso por el nuevo. En Windows un .exe en marcha no se puede sobrescribir pero sí
// renombrar: el actual pasa a .old (se borra en el próximo arranque) y el nuevo ocupa su lugar. Si algo falla a la
// mitad, el actual se restaura.
func Install(exePath string, exe []byte) error {
	next, old := exePath+".new", exePath+".old"

	if err := os.WriteFile(next, exe, 0o755); err != nil {
		return fmt.Errorf("no se pudo escribir la nueva versión: %w", err)
	}

	_ = os.Remove(old)

	if err := os.Rename(exePath, old); err != nil {
		_ = os.Remove(next)

		return fmt.Errorf("no se pudo apartar la versión actual: %w", err)
	}

	if err := os.Rename(next, exePath); err != nil {
		_ = os.Rename(old, exePath) // restaura la versión actual
		_ = os.Remove(next)

		return fmt.Errorf("no se pudo poner la nueva versión: %w", err)
	}

	return nil
}

// CleanOld borra el ejecutable apartado en una actualización anterior (no importa si no existe).
func CleanOld(exePath string) {
	_ = os.Remove(exePath + ".old")
	_ = os.Remove(exePath + ".new")
}
