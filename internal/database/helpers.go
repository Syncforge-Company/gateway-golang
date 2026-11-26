package database

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrNotFound quer dizer nenhuma linha nesta aplicação (a linha de outra aplicação também é "não encontrada").
	ErrNotFound = errors.New("não encontrado")
	// ErrConflict quer dizer que outra transação mudou a linha antes (versão velha).
	ErrConflict = errors.New("conflito de versão")
)

// NotFound transforma "nenhuma linha" em ErrNotFound.
func NotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// IsUniqueViolation diz se um índice único recusou a linha.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// NullTime grava uma hora zerada como NULL.
func NullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// FromNull lê uma hora NULL como a hora zerada.
func FromNull(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// EmptyNull grava uma string vazia como NULL.
func EmptyNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// FromNullString lê uma string NULL como "".
func FromNullString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Collect lê todas as linhas com scan.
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
