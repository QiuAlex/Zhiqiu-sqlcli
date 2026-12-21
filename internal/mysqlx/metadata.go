package mysqlx

import (
	"context"
	"database/sql"
)

// Databases lists schemas visible to the session user.
func (s *Session) Databases(ctx context.Context) ([]string, error) {
	rows, err := s.root.QueryContext(ctx, "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME")
	if err != nil {
		return nil, &QueryError{Op: "list databases", Err: err}
	}
	defer rows.Close()

	databases := make([]string, 0, 16)
	for rows.Next() {
		var name sql.NullString
		if err := rows.Scan(&name); err != nil {
			return nil, &QueryError{Op: "list databases", Err: err}
		}
		if name.Valid {
			databases = append(databases, name.String)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, &QueryError{Op: "list databases", Err: err}
	}
	return databases, nil
}

// Tables lists tables and views in a schema.
func (s *Session) Tables(ctx context.Context, database string) ([]TableInfo, error) {
	if err := validateDatabaseName(database); err != nil {
		return nil, err
	}
	rows, err := s.root.QueryContext(ctx,
		"SELECT TABLE_NAME, TABLE_TYPE, TABLE_COMMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME",
		database,
	)
	if err != nil {
		return nil, &QueryError{Op: "list tables", Err: err}
	}
	defer rows.Close()

	tables := make([]TableInfo, 0, 32)
	for rows.Next() {
		var name, kind, comment sql.NullString
		if err := rows.Scan(&name, &kind, &comment); err != nil {
			return nil, &QueryError{Op: "list tables", Err: err}
		}
		tables = append(tables, TableInfo{
			Name:    name.String,
			Type:    kind.String,
			Comment: comment.String,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, &QueryError{Op: "list tables", Err: err}
	}
	return tables, nil
}

// Columns lists columns of a table or view in ordinal order.
func (s *Session) Columns(ctx context.Context, database, table string) ([]ColumnInfo, error) {
	if err := validateDatabaseName(database); err != nil {
		return nil, err
	}
	if err := validateTableName(table); err != nil {
		return nil, err
	}
	rows, err := s.root.QueryContext(ctx,
		"SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_KEY, COLUMN_DEFAULT, EXTRA, COLUMN_COMMENT "+
			"FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION",
		database, table,
	)
	if err != nil {
		return nil, &QueryError{Op: "list columns", Err: err}
	}
	defer rows.Close()

	columns := make([]ColumnInfo, 0, 16)
	for rows.Next() {
		var (
			name, columnType, nullable, key, extra, comment sql.NullString
			def                                             sql.NullString
		)
		if err := rows.Scan(&name, &columnType, &nullable, &key, &def, &extra, &comment); err != nil {
			return nil, &QueryError{Op: "list columns", Err: err}
		}
		col := ColumnInfo{
			Name:     name.String,
			Type:     columnType.String,
			Nullable: nullable.String == "YES",
			Key:      key.String,
			Extra:    extra.String,
			Comment:  comment.String,
		}
		if def.Valid {
			value := def.String
			col.Default = &value
		}
		columns = append(columns, col)
	}
	if err := rows.Err(); err != nil {
		return nil, &QueryError{Op: "list columns", Err: err}
	}
	return columns, nil
}

// Routines lists stored procedures and functions in a schema.
func (s *Session) Routines(ctx context.Context, database string) ([]RoutineInfo, error) {
	if err := validateDatabaseName(database); err != nil {
		return nil, err
	}
	rows, err := s.root.QueryContext(ctx,
		"SELECT ROUTINE_NAME, ROUTINE_TYPE, DTD_IDENTIFIER, ROUTINE_COMMENT "+
			"FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? "+
			"ORDER BY ROUTINE_TYPE, ROUTINE_NAME",
		database,
	)
	if err != nil {
		return nil, &QueryError{Op: "list routines", Err: err}
	}
	defer rows.Close()

	routines := make([]RoutineInfo, 0, 16)
	for rows.Next() {
		var name, kind, returns, comment sql.NullString
		if err := rows.Scan(&name, &kind, &returns, &comment); err != nil {
			return nil, &QueryError{Op: "list routines", Err: err}
		}
		routines = append(routines, RoutineInfo{
			Name:    name.String,
			Type:    kind.String,
			Returns: returns.String,
			Comment: comment.String,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, &QueryError{Op: "list routines", Err: err}
	}
	return routines, nil
}
