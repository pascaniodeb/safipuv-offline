package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pascaniodeb/safipuv-offline/engine"
)

const (
	reasonMin = 10
	reasonMax = 255
	nameMax   = 60
)

// EmergencyRecord es una emergencia guardada, vigente o revocada.
type EmergencyRecord struct {
	ID            int64
	Emergency     engine.Emergency
	Reason        string
	DeclaredAt    string
	Revoked       bool
	RevokedReason string
}

func checkReason(reason string) (string, error) {
	reason = strings.Join(strings.Fields(reason), " ")

	if n := utf8.RuneCountInString(reason); n < reasonMin || n > reasonMax {
		return "", fmt.Errorf("el motivo debe tener entre %d y %d caracteres", reasonMin, reasonMax)
	}

	return reason, nil
}

func levelsText(levels []engine.Level) string {
	names := make([]string, len(levels))
	for i, level := range levels {
		names[i] = string(level)
	}

	return strings.Join(names, ",")
}

// DeclareEmergency guarda una emergencia. Nunca dos vigentes que se solapen en meses.
func (s *Store) DeclareEmergency(emergency engine.Emergency, reason string) (int64, error) {
	if err := emergency.Validate(); err != nil {
		return 0, err
	}

	reason, err := checkReason(reason)
	if err != nil {
		return 0, err
	}

	name := strings.Join(strings.Fields(emergency.Name), " ")
	if utf8.RuneCountInString(name) > nameMax {
		return 0, fmt.Errorf("el nombre de la deducción especial no puede pasar de %d caracteres", nameMax)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}

	defer func() { _ = tx.Rollback() }()

	var overlapping int
	if err := tx.QueryRow("SELECT COUNT(*) FROM emergencies WHERE revoked_at IS NULL AND from_month <= ? AND to_month >= ?",
		emergency.To, emergency.From).Scan(&overlapping); err != nil {
		return 0, err
	}

	if overlapping > 0 {
		return 0, fmt.Errorf("ya hay una deducción especial vigente que se solapa con esos meses (%s a %s)", emergency.From, emergency.To)
	}

	result, err := tx.Exec("INSERT INTO emergencies(from_month, to_month, percent, levels, reason, declared_at, name) VALUES (?, ?, ?, ?, ?, ?, ?)",
		emergency.From, emergency.To, decimal(emergency.Percent), levelsText(emergency.Levels), reason, time.Now().UTC().Format(time.RFC3339), name)
	if err != nil {
		return 0, err
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}

	return id, tx.Commit()
}

// RevokeEmergency revoca una emergencia: no se borra, queda como historia. Cambiar una emergencia es revocarla y
// declarar otra.
func (s *Store) RevokeEmergency(id int64, reason string) error {
	reason, err := checkReason(reason)
	if err != nil {
		return err
	}

	result, err := s.db.Exec("UPDATE emergencies SET revoked_at = ?, revoked_reason = ? WHERE id = ? AND revoked_at IS NULL",
		time.Now().UTC().Format(time.RFC3339), reason, id)
	if err != nil {
		return err
	}

	if changed, _ := result.RowsAffected(); changed == 0 {
		return fmt.Errorf("no hay una deducción especial vigente con el número %d", id)
	}

	return nil
}

func scanEmergency(scan func(...any) error) (EmergencyRecord, error) {
	var (
		record                      EmergencyRecord
		percent, levels             string
		revokedAt, revokedReasonRaw sql.NullString
	)

	if err := scan(&record.ID, &record.Emergency.From, &record.Emergency.To, &percent, &levels, &record.Reason, &record.DeclaredAt, &revokedAt, &revokedReasonRaw, &record.Emergency.Name); err != nil {
		return record, err
	}

	value, ok := new(big.Rat).SetString(percent)
	if !ok {
		return record, fmt.Errorf("el porcentaje guardado es inválido: %q", percent)
	}

	record.Emergency.Percent = value

	for _, name := range strings.Split(levels, ",") {
		record.Emergency.Levels = append(record.Emergency.Levels, engine.Level(name))
	}

	record.Revoked = revokedAt.Valid
	record.RevokedReason = revokedReasonRaw.String

	return record, nil
}

const emergencyColumns = "id, from_month, to_month, percent, levels, reason, declared_at, revoked_at, revoked_reason, name"

// ActiveEmergency devuelve la emergencia vigente que cubre el mes, o nil si no hay.
func (s *Store) ActiveEmergency(month string) (*engine.Emergency, error) {
	row := s.db.QueryRow("SELECT "+emergencyColumns+" FROM emergencies WHERE revoked_at IS NULL AND from_month <= ? AND to_month >= ? ORDER BY id DESC LIMIT 1", month, month)

	record, err := scanEmergency(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &record.Emergency, nil
}

// Emergencies lista todas, vigentes y revocadas, de la más reciente a la más antigua.
func (s *Store) Emergencies() ([]EmergencyRecord, error) {
	rows, err := s.db.Query("SELECT " + emergencyColumns + " FROM emergencies ORDER BY id DESC")
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var records []EmergencyRecord

	for rows.Next() {
		record, err := scanEmergency(rows.Scan)
		if err != nil {
			return nil, err
		}

		records = append(records, record)
	}

	return records, rows.Err()
}

// SetConvention cambia el nivel al que va la convención de un mes: distrito, región o nación.
func (s *Store) SetConvention(month string, level engine.Level) error {
	if err := s.guardOpen(month); err != nil {
		return err
	}

	if !level.Valid() || level == engine.LevelSector {
		return errors.New("la convención va al distrito, la región o el nivel nacional")
	}

	result, err := s.db.Exec("UPDATE months SET convention_level = ? WHERE month = ?", string(level), month)
	if err != nil {
		return err
	}

	if changed, _ := result.RowsAffected(); changed == 0 {
		return fmt.Errorf("%w: %s", ErrNoMonth, month)
	}

	return nil
}
