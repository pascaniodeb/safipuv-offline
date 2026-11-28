// Herramienta del dueño para firmar las versiones. Nunca se incluye en el ejecutable del tesorero.
//
//	go run ./tools/release keygen [-key RUTA] [-pub internal/update/publickey.txt]
//	go run ./tools/release sign   [-key RUTA] -in dist/SHA256SUMS.txt -out dist/SHA256SUMS.txt.sig
//	go run ./tools/release verify -in dist/SHA256SUMS.txt -sig dist/SHA256SUMS.txt.sig   (con la llave pública del programa)
//
// La llave privada vive en ~/.safipuv-signing/release.key (o en la ruta de SAFIPUV_SIGNING_KEY), con permiso solo
// para el dueño, fuera del proyecto y del repositorio. Quien la tenga puede publicar versiones que los programas
// instalados aceptarán: guárdela como una contraseña y haga una copia en un lugar seguro. Si se pierde, los
// programas ya instalados no podrán actualizarse solos.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("uso: release keygen | release sign -in ARCHIVO -out FIRMA"))
	}

	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	keyPath := flags.String("key", defaultKeyPath(), "ruta de la llave privada")
	pubPath := flags.String("pub", "internal/update/publickey.txt", "dónde escribir la llave pública (keygen)")
	in := flags.String("in", "", "archivo a firmar (sign)")
	out := flags.String("out", "", "archivo de la firma (sign)")
	sig := flags.String("sig", "", "archivo de la firma (verify)")

	_ = flags.Parse(os.Args[2:])

	var err error

	switch os.Args[1] {
	case "keygen":
		err = keygen(*keyPath, *pubPath)
	case "sign":
		err = sign(*keyPath, *in, *out)
	case "verify":
		err = verify(*pubPath, *in, *sig)
	default:
		err = errors.New("comando desconocido: " + os.Args[1])
	}

	if err != nil {
		fail(err)
	}
}

func defaultKeyPath() string {
	if path := os.Getenv("SAFIPUV_SIGNING_KEY"); path != "" {
		return path
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "release.key"
	}

	return filepath.Join(home, ".safipuv-signing", "release.key")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func keygen(keyPath, pubPath string) error {
	if _, err := os.Stat(keyPath); err == nil {
		return fmt.Errorf("ya existe una llave en %s: no se sobrescribe (cambiarla deja sin actualización a los programas ya instalados)", keyPath)
	}

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return err
	}

	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(private.Seed())+"\n"), 0o600); err != nil {
		return err
	}

	if err := os.WriteFile(pubPath, []byte(base64.StdEncoding.EncodeToString(public)+"\n"), 0o644); err != nil {
		return err
	}

	fmt.Printf("Llave privada: %s (guárdela y haga una copia segura; no la suba a ningún lado)\nLlave pública: %s\n", keyPath, pubPath)

	return nil
}

func loadPrivate(keyPath string) (ed25519.PrivateKey, error) {
	text, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("no se pudo leer la llave privada %s: %w", keyPath, err)
	}

	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("la llave privada no es válida")
	}

	return ed25519.NewKeyFromSeed(seed), nil
}

func sign(keyPath, in, out string) error {
	if in == "" || out == "" {
		return errors.New("faltan -in y -out")
	}

	private, err := loadPrivate(keyPath)
	if err != nil {
		return err
	}

	message, err := os.ReadFile(in)
	if err != nil {
		return err
	}

	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(private, message))

	return os.WriteFile(out, []byte(signature+"\n"), 0o644)
}

// verify comprueba que la firma corresponde a la llave pública que lleva el programa: así no se publica una versión
// firmada con una llave distinta, que los programas instalados rechazarían.
func verify(pubPath, in, sig string) error {
	if in == "" || sig == "" {
		return errors.New("faltan -in y -sig")
	}

	pubText, err := os.ReadFile(pubPath)
	if err != nil {
		return err
	}

	public, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(pubText)))
	if err != nil || len(public) != ed25519.PublicKeySize {
		return errors.New("la llave pública no es válida")
	}

	message, err := os.ReadFile(in)
	if err != nil {
		return err
	}

	sigText, err := os.ReadFile(sig)
	if err != nil {
		return err
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigText)))
	if err != nil || !ed25519.Verify(ed25519.PublicKey(public), message, raw) {
		return errors.New("la firma NO corresponde a la llave pública del programa")
	}

	fmt.Println("Firma válida con la llave pública del programa.")

	return nil
}
