package mysqlx

import (
	"context"
	"errors"
)

// Sentinel errors returned by the core layer and mapped to HTTP statuses.
var (
	ErrSessionNotFound = errors.New("session not found")
	ErrTooManySessions = errors.New("too many sessions")
	ErrReadOnly        = errors.New("read-only mode: statement is not allowed")
	ErrEmptySQL        = errors.New("SQL is empty")
)

// DialError wraps a failure to reach the MySQL server (as opposed to a MySQL
// server-side error).
type DialError struct {
	Err error
}

func (e *DialError) Error() string { return "cannot connect to MySQL: " + e.Err.Error() }
func (e *DialError) Unwrap() error { return e.Err }

// QueryError wraps an error that happened while browsing metadata or executing
// SQL, keeping the session id in the message for context.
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
	ServerVersion string `json:"serverVersion"`
	Database      string `json:"database"`
}

// TableInfo describes a table or view for the object tree.
type TableInfo struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Comment string `json:"comment"`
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

// QueryRequest is the payload for executing one SQL statement.
type QueryRequest struct {
	SQL      string `json:"sql"`
	Database string `json:"database"`
}

// QueryResult is the response of executing one SQL statement.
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

// Backend is the session-facing surface used by the HTTP layer. *Manager
// implements it; tests can provide a fake.
type Backend interface {
	Connect(ctx context.Context, cfg ConnConfig) (SessionInfo, error)
	Disconnect(id string) bool
	Databases(ctx context.Context, id string) ([]string, error)
	Tables(ctx context.Context, id, db string) ([]TableInfo, error)
	Columns(ctx context.Context, id, db, table string) ([]ColumnInfo, error)
	Query(ctx context.Context, id string, req QueryRequest, readOnly bool) (QueryResult, error)
	CloseAll()
}
