package store

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Identity es a quién pertenece este programa: el sector (de él se derivan distrito y región con el catálogo) y el
// tesorero que lo lleva. Es una sola fila, y vive solo en la computadora del tesorero.
type Identity struct {
	SectorCode   string
	FirstNames   string
	LastNames    string
	Nationality  string // V o E
	Cedula       string // solo dígitos
	RegisteredAt string
}

var cedulaShape = regexp.MustCompile(`^[0-9]{6,9}$`)

// FullName es el nombre completo como se muestra.
func (i Identity) FullName() string { return i.FirstNames + " " + i.LastNames }

// ErrIdentityInvalid envuelve los errores de validación de la identidad.
var ErrIdentityInvalid = errors.New("datos del tesorero inválidos")

// CleanIdentity normaliza (mayúsculas, espacios, cédula sin puntos) y valida, sin tocar la base. Devuelve el error por
// campo: nombres, apellidos, nacionalidad, cedula y sector.
func CleanIdentity(identity Identity) (Identity, map[string]string) {
	errs := map[string]string{}

	identity.FirstNames = strings.ToUpper(strings.Join(strings.Fields(identity.FirstNames), " "))
	identity.LastNames = strings.ToUpper(strings.Join(strings.Fields(identity.LastNames), " "))
	identity.Nationality = strings.ToUpper(strings.TrimSpace(identity.Nationality))
	identity.Cedula = strings.NewReplacer(".", "", " ", "", "-", "").Replace(identity.Cedula)
	identity.SectorCode = strings.TrimSpace(identity.SectorCode)

	if n := utf8.RuneCountInString(identity.FirstNames); n < 2 || n > 80 {
		errs["nombres"] = "Escriba los nombres (entre 2 y 80 letras)."
	}

	if n := utf8.RuneCountInString(identity.LastNames); n < 2 || n > 80 {
		errs["apellidos"] = "Escriba los apellidos (entre 2 y 80 letras)."
	}

	if identity.Nationality != "V" && identity.Nationality != "E" {
		errs["nacionalidad"] = "Elija V (venezolano) o E (extranjero)."
	}

	if !cedulaShape.MatchString(identity.Cedula) {
		errs["cedula"] = "La cédula debe tener entre 6 y 9 dígitos, sin letras. Por ejemplo, 12345678."
	}

	if identity.SectorCode == "" {
		errs["sector"] = "Elija el sector al que pertenece este programa."
	}

	return identity, errs
}

// Identity devuelve la identidad registrada, o false si aún no se registró.
func (s *Store) Identity() (Identity, bool, error) {
	var identity Identity

	err := s.db.QueryRow("SELECT sector_code, first_names, last_names, nationality, cedula, registered_at FROM identity WHERE id = 1").
		Scan(&identity.SectorCode, &identity.FirstNames, &identity.LastNames, &identity.Nationality, &identity.Cedula, &identity.RegisteredAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Identity{}, false, nil
	}

	if err != nil {
		return Identity{}, false, err
	}

	return identity, true, nil
}

// SaveIdentity registra (o corrige) la identidad. Conserva la fecha del primer registro.
func (s *Store) SaveIdentity(identity Identity) error {
	clean, errs := CleanIdentity(identity)
	if len(errs) > 0 {
		return fmt.Errorf("%w: %v", ErrIdentityInvalid, errs)
	}

	_, err := s.db.Exec(`INSERT INTO identity(id, sector_code, first_names, last_names, nationality, cedula, registered_at)
VALUES (1, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET sector_code = excluded.sector_code, first_names = excluded.first_names,
	last_names = excluded.last_names, nationality = excluded.nationality, cedula = excluded.cedula`,
		clean.SectorCode, clean.FirstNames, clean.LastNames, clean.Nationality, clean.Cedula, time.Now().UTC().Format(time.RFC3339))

	return err
}
