package mysqlx

import (
	"context"

	"sqlclient/internal/dbx"
)

// Shared backend types are aliases of the dbx definitions so the HTTP layer
// and both database backends speak the same vocabulary.
type (
	ConnConfig      = dbx.ConnConfig
	ValidationError = dbx.ValidationError
	DialError       = dbx.DialError
	QueryError      = dbx.QueryError
	SessionInfo     = dbx.SessionInfo
	TableInfo       = dbx.TableInfo
	ColumnInfo      = dbx.ColumnInfo
	RoutineInfo     = dbx.RoutineInfo
	ColumnMeta      = dbx.ColumnMeta
	QueryRequest    = dbx.QueryRequest
	QueryResult     = dbx.QueryResult
)

// Sentinel errors returned by the core layer and mapped to HTTP statuses.
var (
	ErrSessionNotFound = dbx.ErrSessionNotFound
	ErrTooManySessions = dbx.ErrTooManySessions
	ErrReadOnly        = dbx.ErrReadOnly
	ErrEmptySQL        = dbx.ErrEmptySQL
)

// StatementType values in QueryResult.
const (
	StatementQuery = dbx.StatementQuery
	StatementExec  = dbx.StatementExec
)

// Backend is the MySQL session-facing surface used by the HTTP layer.
// *Manager implements it; tests can provide a fake.
type Backend interface {
	dbx.Backend
	Tables(ctx context.Context, id, db string) ([]TableInfo, error)
	Columns(ctx context.Context, id, db, table string) ([]ColumnInfo, error)
	Routines(ctx context.Context, id, db string) ([]RoutineInfo, error)
}
