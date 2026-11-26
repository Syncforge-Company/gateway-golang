package database

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrNotFound means no row in this application (another application's row is "not found" too).
	ErrNotFound = errors.New("não encontrado")
	// ErrConflict means someone else changed the row first (stale version).
	ErrConflict = errors.New("conflito de versão")
)

// NotFound turns "no rows" into ErrNotFound.
func NotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// IsUniqueViolation reports a unique index refusing the row.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// NullTime stores a zero time as NULL.
func NullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// FromNull reads a NULL time as the zero time.
func FromNull(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// EmptyNull stores an empty string as NULL.
func EmptyNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// FromNullString reads a NULL string as "".
func FromNullString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Collect scans every row with scan.
func Collect[T any](rows pgx.Rows, err error, scan func(pgx.Row) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
