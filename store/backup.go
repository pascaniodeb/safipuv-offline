package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// BackupInto copia toda la base abierta en dest mediante VACUUM INTO, el método seguro de
// SQLite: no copia el archivo en caliente, sino que escribe una base de datos completa y
// consistente. dest no debe existir; si existe, VACUUM INTO falla.
func (s *Store) BackupInto(dest string) error {
	if _, err := s.db.Exec("VACUUM INTO ?", dest); err != nil {
		return fmt.Errorf("no se pudo crear la copia de seguridad con VACUUM INTO: %w", err)
	}

	return nil
}

// ValidarBaseSAFIPUV comprueba que path sea una base de datos de SAFIPUV: encabezado SQLite,
// versión de esquema coincidente con el programa y las tablas esperadas presentes. No modifica
// el archivo (se abre de solo lectura).
func ValidarBaseSAFIPUV(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("no se puede leer la copia: %w", err)
	}

	if len(data) < 16 || string(data[:16]) != "SQLite format 3\x00" {
		return errors.New("la copia no es una base de datos SQLite")
	}

	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return fmt.Errorf("no se puede abrir la copia: %w", err)
	}
	defer db.Close()

	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("no se puede leer la versión de la copia: %w", err)
	}
	if version != SchemaVersion {
		return fmt.Errorf("la copia es de la versión %d del esquema, se esperaba %d", version, SchemaVersion)
	}

	expected := []string{"months", "report_rows", "temporaries", "entries", "ledger",
		"postings", "openings", "emergencies", "fund_openings"}
	found := map[string]bool{}

	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return fmt.Errorf("no se puede leer las tablas de la copia: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		found[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}

	faltantes := make([]string, 0, len(expected))
	for _, nombre := range expected {
		if !found[nombre] {
			faltantes = append(faltantes, nombre)
		}
	}
	if len(faltantes) > 0 {
		return fmt.Errorf("la copia no tiene las tablas esperadas: %s", strings.Join(faltantes, ", "))
	}

	return nil
}
