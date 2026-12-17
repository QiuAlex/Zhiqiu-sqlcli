package mysqlx

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// readOnlyKeywords are the leading keywords allowed in read-only mode. They are
// also the statements executed through QueryContext; all other statements are
// executed through ExecContext.
var readOnlyKeywords = map[string]bool{
	"SELECT":   true,
	"SHOW":     true,
	"DESCRIBE": true,
	"DESC":     true,
	"EXPLAIN":  true,
	"WITH":     true,
	"TABLE":    true,
	"VALUES":   true,
}

// firstSQLKeyword strips leading whitespace, comments and opening parentheses
// and returns the first keyword in upper case (empty if there is none).
func firstSQLKeyword(sql string) string {
	s := sql
	for {
		trimmed := strings.TrimLeft(s, " \t\r\n\f\v(")
		s = trimmed
		switch {
		case strings.HasPrefix(s, "--"), strings.HasPrefix(s, "#"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = s[i+1:]
				continue
			}
			return ""
		case strings.HasPrefix(s, "/*"):
			i := strings.Index(s[2:], "*/")
			if i < 0 {
				return ""
			}
			s = s[2+i+2:]
			continue
		}
		break
	}
	i := 0
	for i < len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			i++
			continue
		}
		break
	}
	return strings.ToUpper(s[:i])
}

// IsReadOnlyStatement reports whether the statement starts with a read-only
// keyword. It is a best-effort guard, not a security boundary.
func IsReadOnlyStatement(sql string) bool {
	return readOnlyKeywords[firstSQLKeyword(sql)]
}

// Execute runs one SQL statement and returns its result. In read-only mode
// non-read statements are rejected before touching MySQL.
func (s *Session) Execute(ctx context.Context, req QueryRequest, readOnly bool, maxRows int) (QueryResult, error) {
	if err := validateSQL(req.SQL); err != nil {
		return QueryResult{}, err
	}
	if req.Database != "" {
		if err := validateDatabaseName(req.Database); err != nil {
			return QueryResult{}, err
		}
	}
	keyword := firstSQLKeyword(req.SQL)
	if keyword == "" {
		return QueryResult{}, ErrEmptySQL
	}
	isRead := readOnlyKeywords[keyword]
	if readOnly && !isRead {
		return QueryResult{}, ErrReadOnly
	}
	if maxRows <= 0 {
		maxRows = 1000
	}

	pool, err := s.poolFor(req.Database)
	if err != nil {
		return QueryResult{}, &QueryError{Op: "open database pool", Err: err}
	}

	start := time.Now()
	if isRead {
		return executeQuery(ctx, pool, req, maxRows, start)
	}
	return executeExec(ctx, pool, req, start)
}

func executeQuery(ctx context.Context, pool *sql.DB, req QueryRequest, maxRows int, start time.Time) (QueryResult, error) {
	rows, err := pool.QueryContext(ctx, req.SQL)
	if err != nil {
		return QueryResult{}, wrapQueryErr(ctx, "query", err)
	}
	defer rows.Close()

	colTypes, err := rows.ColumnTypes()
	if err != nil {
		return QueryResult{}, wrapQueryErr(ctx, "read columns", err)
	}
	columns := make([]ColumnMeta, len(colTypes))
	for i, ct := range colTypes {
		columns[i] = ColumnMeta{Name: ct.Name(), Type: ct.DatabaseTypeName()}
	}

	result := QueryResult{
		Columns:       columns,
		Rows:          make([][]any, 0),
		StatementType: StatementQuery,
		Database:      req.Database,
	}

	values := make([]any, len(columns))
	scanTargets := make([]any, len(columns))
	for i := range values {
		scanTargets[i] = &values[i]
	}

	for rows.Next() {
		if len(result.Rows) >= maxRows {
			result.Truncated = true
			break
		}
		if err := rows.Scan(scanTargets...); err != nil {
			return QueryResult{}, wrapQueryErr(ctx, "scan row", err)
		}
		row := make([]any, len(columns))
		for i, v := range values {
			row[i] = convertValue(v)
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return QueryResult{}, wrapQueryErr(ctx, "read rows", err)
	}

	result.RowCount = len(result.Rows)
	result.DurationMs = elapsedMs(start)
	return result, nil
}

func executeExec(ctx context.Context, pool *sql.DB, req QueryRequest, start time.Time) (QueryResult, error) {
	res, err := pool.ExecContext(ctx, req.SQL)
	if err != nil {
		return QueryResult{}, wrapQueryErr(ctx, "execute", err)
	}
	affected, _ := res.RowsAffected()
	lastID, _ := res.LastInsertId()
	return QueryResult{
		Columns:       make([]ColumnMeta, 0),
		Rows:          make([][]any, 0),
		AffectedRows:  affected,
		LastInsertID:  lastID,
		DurationMs:    elapsedMs(start),
		StatementType: StatementExec,
		Database:      req.Database,
	}, nil
}

func wrapQueryErr(ctx context.Context, op string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return &QueryError{Op: op, Err: err}
}

func elapsedMs(start time.Time) float64 {
	return float64(time.Since(start).Nanoseconds()) / 1e6
}
