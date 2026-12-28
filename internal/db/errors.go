package db

import (
	"database/sql"
	"errors"
	"fmt"
)

// ErrNotFound is the sentinel a lookup returns when no row matched. Callers
// test errors.Is(err, ErrNotFound); the driver's "sql: no rows in result set"
// text never reaches a user.
var ErrNotFound = errors.New("not found")

// notFoundError carries a readable message and matches ErrNotFound without
// appending the sentinel's own text to Error().
type notFoundError struct{ msg string }

func (e notFoundError) Error() string        { return e.msg }
func (e notFoundError) Is(target error) bool { return target == ErrNotFound }

// notFound turns a mode="row" Scan into a clean not-found error when the query
// matched nothing. Any other failure is returned untouched so a real database
// error is not dressed up as "not found".
func notFound(err error, msg string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return notFoundError{msg: msg}
	}
	return err
}

func notFoundf(err error, format string, args ...any) error {
	return notFound(err, fmt.Sprintf(format, args...))
}
