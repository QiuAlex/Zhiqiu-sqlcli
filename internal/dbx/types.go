// Package dbx defines the backend-neutral types and interfaces shared by the
// MySQL and Redis implementations and the HTTP layer.
package dbx

import (
	"context"
	"errors"
)

// Supported backend kinds.
const (
	KindMySQL = "mysql"
	KindRedis = "redis"
)

// Sentinel errors returned by the core layers and mapped to HTTP statuses.
var (
	ErrSessionNotFound = errors.New("session not found")
	ErrTooManySessions = errors.New("too many sessions")
	ErrReadOnly        = errors.New("read-only mode: statement is not allowed")
	ErrEmptySQL        = errors.New("SQL is empty")
)

// ValidationError reports invalid connection input.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// DialError wraps a failure to reach a database server (as opposed to a
// server-side error). Kind defaults to "MySQL" when empty.
type DialError struct {
	Kind string
	Err  error
}

func (e *DialError) Error() string {
	kind := e.Kind
	if kind == "" {
		kind = "MySQL"
	}
	return "cannot connect to " + kind + ": " + e.Err.Error()
}

func (e *DialError) Unwrap() error { return e.Err }

// QueryError wraps an error that happened while browsing metadata, reading
// keys or executing a command.
type QueryError struct {
	Op  string
	Err error
}

func (e *QueryError) Error() string {
	if e.Op == "" {
		return e.Err.Error()
	}
	return e.Op + ": " + e.Err.Error()
}

func (e *QueryError) Unwrap() error { return e.Err }

// SessionInfo is returned when a session is created.
type SessionInfo struct {
	SessionID     string `json:"sessionId"`
	Kind          string `json:"kind"`
	ServerVersion string `json:"serverVersion"`
	Database      string `json:"database"`
}

// TableInfo describes a table or view for the object tree.
type TableInfo struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Comment string `json:"comment"`
}

// RoutineInfo describes a stored procedure or function for the object tree.
type RoutineInfo struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Returns string `json:"returns,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// ColumnInfo describes a table column.
type ColumnInfo struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Nullable bool    `json:"nullable"`
	Key      string  `json:"key"`
	Default  *string `json:"default"`
	Extra    string  `json:"extra"`
	Comment  string  `json:"comment"`
}

// ColumnMeta is the result-set column header.
type ColumnMeta struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// QueryRequest is the payload for executing one SQL statement or Redis command.
type QueryRequest struct {
	SQL      string `json:"sql"`
	Database string `json:"database"`
}

// QueryResult is the response of executing one statement or command.
type QueryResult struct {
	Columns       []ColumnMeta `json:"columns"`
	Rows          [][]any      `json:"rows"`
	RowCount      int          `json:"rowCount"`
	Truncated     bool         `json:"truncated"`
	AffectedRows  int64        `json:"affectedRows"`
	LastInsertID  int64        `json:"lastInsertId,omitempty"`
	DurationMs    float64      `json:"durationMs"`
	StatementType string       `json:"statementType"`
	Database      string       `json:"database,omitempty"`
}

// StatementType values in QueryResult.
const (
	StatementQuery = "query"
	StatementExec  = "exec"
)

// KeyInfo describes one Redis key in a SCAN page.
type KeyInfo struct {
	Key  string `json:"key"`
	Type string `json:"type"`
	TTL  int64  `json:"ttl"` // seconds; -1 means no expiry, -2 means the key vanished
}

// KeyPage is one page of Redis keys returned by SCAN.
type KeyPage struct {
	Keys   []KeyInfo `json:"keys"`
	Cursor uint64    `json:"cursor"`
	Done   bool      `json:"done"`
}

// Backend is the session-facing surface shared by every database backend.
type Backend interface {
	Connect(ctx context.Context, cfg ConnConfig) (SessionInfo, error)
	Disconnect(id string) bool
	Databases(ctx context.Context, id string) ([]string, error)
	Query(ctx context.Context, id string, req QueryRequest, readOnly bool) (QueryResult, error)
	CloseAll()
}

// KeyBackend is implemented by backends that support browsing keys (Redis).
type KeyBackend interface {
	Backend
	Keys(ctx context.Context, id, db string, cursor uint64, match string, count int64) (KeyPage, error)
}
