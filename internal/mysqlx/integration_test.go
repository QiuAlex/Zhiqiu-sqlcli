package mysqlx

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// TestIntegrationMySQL runs against a real server when MYSQL_TEST_DSN is set,
// for example: user:password@tcp(127.0.0.1:3306)/mysql
func TestIntegrationMySQL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("MYSQL_TEST_DSN"))
	if dsn == "" {
		t.Skip("MYSQL_TEST_DSN not set; skipping real MySQL integration test")
	}

	parsed, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse MYSQL_TEST_DSN: %v", err)
	}
	if parsed.Net != "" && parsed.Net != "tcp" {
		t.Fatalf("MYSQL_TEST_DSN must use tcp, got %q", parsed.Net)
	}
	host, portText, err := net.SplitHostPort(parsed.Addr)
	if err != nil {
		t.Fatalf("parse MYSQL_TEST_DSN address %q: %v", parsed.Addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse MYSQL_TEST_DSN port %q: %v", portText, err)
	}
	tlsMode := parsed.TLSConfig
	switch tlsMode {
	case "preferred", "false", "true", "skip-verify":
	default:
		tlsMode = "preferred"
	}

	cfg := ConnConfig{
		Host:     host,
		Port:     port,
		User:     parsed.User,
		Password: parsed.Passwd,
		Database: parsed.DBName,
		TLS:      tlsMode,
	}.Normalize()

	mgr := NewManager(ManagerOptions{MaxSessions: 2, SessionIdle: time.Minute, MaxRows: 3})
	defer mgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	info, err := mgr.Connect(ctx, cfg)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer mgr.Disconnect(info.SessionID)
	if info.SessionID == "" || info.ServerVersion == "" {
		t.Fatalf("unexpected session info: %+v", info)
	}
	sid := info.SessionID

	databases, err := mgr.Databases(ctx, sid)
	if err != nil {
		t.Fatalf("Databases: %v", err)
	}
	if !containsString(databases, "information_schema") {
		t.Fatalf("Databases did not include information_schema: %v", databases)
	}

	tables, err := mgr.Tables(ctx, sid, "information_schema")
	if err != nil {
		t.Fatalf("Tables: %v", err)
	}
	if !containsTable(tables, "TABLES") {
		t.Fatalf("information_schema.TABLES not found; got %d tables", len(tables))
	}

	columns, err := mgr.Columns(ctx, sid, "information_schema", "TABLES")
	if err != nil {
		t.Fatalf("Columns: %v", err)
	}
	if !containsColumn(columns, "TABLE_NAME") {
		t.Fatalf("information_schema.TABLES.TABLE_NAME not found")
	}

	res, err := mgr.Query(ctx, sid, QueryRequest{
		SQL: "SELECT 1 AS n, NULL AS empty_val, CAST('中文' AS CHAR) AS txt, " +
			"CAST(18446744073709551615 AS UNSIGNED) AS big_val, " +
			"CAST('12345678901234567890.1234567890' AS DECIMAL(30,10)) AS dec_val, " +
			"UNHEX('FF00') AS bin_val",
	}, false)
	if err != nil {
		t.Fatalf("Query values: %v", err)
	}
	if res.StatementType != StatementQuery || res.RowCount != 1 || len(res.Rows) != 1 {
		t.Fatalf("unexpected result shape: %+v", res)
	}
	if len(res.Columns) != 6 || res.Columns[0].Name != "n" {
		t.Fatalf("unexpected columns: %+v", res.Columns)
	}
	want := []any{"1", nil, "中文", "18446744073709551615", "12345678901234567890.1234567890", "0xff00"}
	for i, w := range want {
		if res.Rows[0][i] != w {
			t.Errorf("column %d = %#v, want %#v", i, res.Rows[0][i], w)
		}
	}

	truncated, err := mgr.Query(ctx, sid, QueryRequest{
		SQL: "SELECT 1 AS v UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5",
	}, false)
	if err != nil {
		t.Fatalf("Query truncation: %v", err)
	}
	if !truncated.Truncated || truncated.RowCount != 3 || len(truncated.Rows) != 3 {
		t.Fatalf("expected truncation at 3 rows, got count=%d truncated=%v", truncated.RowCount, truncated.Truncated)
	}

	if _, err := mgr.Query(ctx, sid, QueryRequest{SQL: "INSERT INTO nonexistent_table VALUES (1)"}, true); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only query error = %v, want ErrReadOnly", err)
	}

	execRes, err := mgr.Query(ctx, sid, QueryRequest{SQL: "SET @sqlclient_test = 1"}, false)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if execRes.StatementType != StatementExec || len(execRes.Columns) != 0 || len(execRes.Rows) != 0 {
		t.Fatalf("unexpected exec result: %+v", execRes)
	}

	timeoutCtx, timeoutCancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer timeoutCancel()
	if _, err := mgr.Query(timeoutCtx, sid, QueryRequest{SQL: "SELECT SLEEP(2)"}, true); err == nil {
		t.Fatal("expected timeout error from SELECT SLEEP(2)")
	}

	if !mgr.Disconnect(sid) {
		t.Fatal("Disconnect returned false")
	}
	if _, err := mgr.Databases(ctx, sid); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("after disconnect error = %v, want ErrSessionNotFound", err)
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func containsTable(items []TableInfo, want string) bool {
	for _, item := range items {
		if item.Name == want {
			return true
		}
	}
	return false
}

func containsColumn(items []ColumnInfo, want string) bool {
	for _, item := range items {
		if item.Name == want {
			return true
		}
	}
	return false
}
