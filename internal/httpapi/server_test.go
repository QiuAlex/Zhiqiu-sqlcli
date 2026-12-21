package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-sql-driver/mysql"

	"sqlclient/internal/mysqlx"
)

type fakeBackend struct {
	connectFn    func(ctx context.Context, cfg mysqlx.ConnConfig) (mysqlx.SessionInfo, error)
	disconnectFn func(id string) bool
	databasesFn  func(ctx context.Context, id string) ([]string, error)
	tablesFn     func(ctx context.Context, id, db string) ([]mysqlx.TableInfo, error)
	columnsFn    func(ctx context.Context, id, db, table string) ([]mysqlx.ColumnInfo, error)
	routinesFn   func(ctx context.Context, id, db string) ([]mysqlx.RoutineInfo, error)
	queryFn      func(ctx context.Context, id string, req mysqlx.QueryRequest, readOnly bool) (mysqlx.QueryResult, error)

	closedAll bool
}

func (f *fakeBackend) Connect(ctx context.Context, cfg mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
	if f.connectFn != nil {
		return f.connectFn(ctx, cfg)
	}
	return mysqlx.SessionInfo{SessionID: "s1", ServerVersion: "8.0-test", Database: cfg.Database}, nil
}

func (f *fakeBackend) Disconnect(id string) bool {
	if f.disconnectFn != nil {
		return f.disconnectFn(id)
	}
	return id == "s1"
}

func (f *fakeBackend) Databases(ctx context.Context, id string) ([]string, error) {
	if f.databasesFn != nil {
		return f.databasesFn(ctx, id)
	}
	return []string{"app", "information_schema"}, nil
}

func (f *fakeBackend) Tables(ctx context.Context, id, db string) ([]mysqlx.TableInfo, error) {
	if f.tablesFn != nil {
		return f.tablesFn(ctx, id, db)
	}
	return []mysqlx.TableInfo{{Name: "users", Type: "BASE TABLE"}}, nil
}

func (f *fakeBackend) Columns(ctx context.Context, id, db, table string) ([]mysqlx.ColumnInfo, error) {
	if f.columnsFn != nil {
		return f.columnsFn(ctx, id, db, table)
	}
	return []mysqlx.ColumnInfo{{Name: "id", Type: "int", Nullable: false, Key: "PRI"}}, nil
}

func (f *fakeBackend) Routines(ctx context.Context, id, db string) ([]mysqlx.RoutineInfo, error) {
	if f.routinesFn != nil {
		return f.routinesFn(ctx, id, db)
	}
	return []mysqlx.RoutineInfo{{Name: "rebuild_cache", Type: "PROCEDURE"}}, nil
}

func (f *fakeBackend) Query(ctx context.Context, id string, req mysqlx.QueryRequest, readOnly bool) (mysqlx.QueryResult, error) {
	if f.queryFn != nil {
		return f.queryFn(ctx, id, req, readOnly)
	}
	return mysqlx.QueryResult{
		Columns:       []mysqlx.ColumnMeta{{Name: "n", Type: "INT"}},
		Rows:          [][]any{{"1"}},
		RowCount:      1,
		DurationMs:    1.5,
		StatementType: mysqlx.StatementQuery,
	}, nil
}

func (f *fakeBackend) CloseAll() { f.closedAll = true }

var _ mysqlx.Backend = (*fakeBackend)(nil)

func newTestServer(t *testing.T, fake *fakeBackend, mutate func(*Config)) *httptest.Server {
	t.Helper()
	cfg := Config{
		MySQL:          fake,
		StaticFS:       fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")}},
		MaxRows:        100,
		MaxSQLLength:   1024,
		QueryTimeout:   time.Second,
		ConnectTimeout: time.Second,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	srv := httptest.NewServer(New(cfg).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func doJSON(t *testing.T, srv *httptest.Server, method, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, bodyReader)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func decodeBody[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return out
}

func errorCode(t *testing.T, resp *http.Response) string {
	t.Helper()
	env := decodeBody[errorEnvelope](t, resp)
	return env.Error.Code
}

func TestHealthAndSecurityHeaders(t *testing.T) {
	srv := newTestServer(t, &fakeBackend{}, nil)

	resp := doJSON(t, srv, http.MethodGet, "/api/health", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("X-Frame-Options") != "DENY" ||
		resp.Header.Get("Referrer-Policy") != "no-referrer" ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") ||
		resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("missing security headers: %+v", resp.Header)
	}
	if body := decodeBody[map[string]string](t, resp); body["status"] != "ok" {
		t.Fatalf("health body = %+v", body)
	}

	staticResp := doJSON(t, srv, http.MethodGet, "/", "", nil)
	if staticResp.StatusCode != http.StatusOK {
		t.Fatalf("static status = %d", staticResp.StatusCode)
	}
	if got := staticResp.Header.Get("Content-Security-Policy"); got == "" {
		t.Fatal("static response missing CSP")
	}
}

func TestConnectSuccessAndPasswordNotLeaked(t *testing.T) {
	var gotCfg mysqlx.ConnConfig
	fake := &fakeBackend{connectFn: func(_ context.Context, cfg mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
		gotCfg = cfg
		return mysqlx.SessionInfo{SessionID: "s-123", ServerVersion: "8.0.36", Database: "app"}, nil
	}}
	srv := newTestServer(t, fake, nil)

	resp := doJSON(t, srv, http.MethodPost, "/api/connect",
		`{"host":"127.0.0.1","port":3306,"user":"root","password":"super-secret","database":"app","tls":"preferred"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body code = %s", resp.StatusCode, errorCode(t, resp))
	}
	raw := readAllString(t, resp)
	if strings.Contains(raw, "super-secret") {
		t.Fatalf("response leaked password: %s", raw)
	}
	var info mysqlx.SessionInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if info.SessionID != "s-123" || info.ServerVersion != "8.0.36" || info.Database != "app" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if gotCfg.Password != "super-secret" || gotCfg.Host != "127.0.0.1" || gotCfg.User != "root" {
		t.Fatalf("backend did not receive config: %+v", gotCfg)
	}
}

func TestConnectErrors(t *testing.T) {
	t.Run("validation", func(t *testing.T) {
		fake := &fakeBackend{connectFn: func(context.Context, mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
			return mysqlx.SessionInfo{}, &mysqlx.ValidationError{Field: "user", Message: "用户名不能为空"}
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":""}`, nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_request" {
			t.Fatalf("status = %d, want 400 invalid_request", resp.StatusCode)
		}
	})

	t.Run("mysql auth error", func(t *testing.T) {
		fake := &fakeBackend{connectFn: func(context.Context, mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
			return mysqlx.SessionInfo{}, &mysql.MySQLError{Number: 1045, Message: "Access denied for user 'root'"}
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root","password":"bad"}`, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", resp.StatusCode)
		}
		env := decodeBody[errorEnvelope](t, resp)
		if env.Error.Code != "mysql_error" || env.Error.MySQLCode != 1045 || env.Error.Message == "" {
			t.Fatalf("unexpected error: %+v", env.Error)
		}
	})

	t.Run("dial error", func(t *testing.T) {
		fake := &fakeBackend{connectFn: func(context.Context, mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
			return mysqlx.SessionInfo{}, &mysqlx.DialError{Err: errors.New("connection refused")}
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}`, nil)
		if resp.StatusCode != http.StatusBadGateway || errorCode(t, resp) != "connect_failed" {
			t.Fatalf("status = %d, want 502 connect_failed", resp.StatusCode)
		}
	})

	t.Run("connect timeout", func(t *testing.T) {
		fake := &fakeBackend{connectFn: func(ctx context.Context, _ mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
			<-ctx.Done()
			return mysqlx.SessionInfo{}, ctx.Err()
		}}
		srv := newTestServer(t, fake, func(c *Config) { c.ConnectTimeout = 20 * time.Millisecond })
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}`, nil)
		if resp.StatusCode != http.StatusGatewayTimeout || errorCode(t, resp) != "connect_timeout" {
			t.Fatalf("status = %d, want 504 connect_timeout", resp.StatusCode)
		}
	})

	t.Run("too many sessions", func(t *testing.T) {
		fake := &fakeBackend{connectFn: func(context.Context, mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
			return mysqlx.SessionInfo{}, mysqlx.ErrTooManySessions
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}`, nil)
		if resp.StatusCode != http.StatusTooManyRequests || errorCode(t, resp) != "too_many_sessions" {
			t.Fatalf("status = %d, want 429 too_many_sessions", resp.StatusCode)
		}
	})
}

func TestRequestBodyValidation(t *testing.T) {
	srv := newTestServer(t, &fakeBackend{}, nil)

	t.Run("empty body", func(t *testing.T) {
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", "", map[string]string{"Content-Type": "application/json"})
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_json" {
			t.Fatalf("status = %d, want 400 invalid_json", resp.StatusCode)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":`, nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_json" {
			t.Fatalf("status = %d, want 400 invalid_json", resp.StatusCode)
		}
	})

	t.Run("unknown field", func(t *testing.T) {
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root","extra":1}`, nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_json" {
			t.Fatalf("status = %d, want 400 invalid_json", resp.StatusCode)
		}
	})

	t.Run("trailing json", func(t *testing.T) {
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}{"user":"x"}`, nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_json" {
			t.Fatalf("status = %d, want 400 invalid_json", resp.StatusCode)
		}
	})

	t.Run("oversized body", func(t *testing.T) {
		body := `{"host":"` + strings.Repeat("a", defaultMaxBodyBytes) + `","user":"root"}`
		resp := doJSON(t, srv, http.MethodPost, "/api/connect", body, nil)
		if resp.StatusCode != http.StatusRequestEntityTooLarge || errorCode(t, resp) != "request_too_large" {
			t.Fatalf("status = %d, want 413 request_too_large", resp.StatusCode)
		}
	})
}

func TestContentTypeAndOriginProtection(t *testing.T) {
	fake := &fakeBackend{}
	srv := newTestServer(t, fake, nil)

	resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}`, map[string]string{"Content-Type": "text/plain"})
	if resp.StatusCode != http.StatusUnsupportedMediaType || errorCode(t, resp) != "unsupported_media_type" {
		t.Fatalf("status = %d, want 415", resp.StatusCode)
	}

	resp = doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}`, map[string]string{"Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "cross_origin_denied" {
		t.Fatalf("status = %d, want 403 cross_origin_denied", resp.StatusCode)
	}

	resp = doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}`, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "cross_origin_denied" {
		t.Fatalf("status = %d, want 403 cross_origin_denied", resp.StatusCode)
	}

	// Same-origin requests are accepted.
	resp = doJSON(t, srv, http.MethodPost, "/api/connect", `{"user":"root"}`, map[string]string{
		"Origin":         srv.URL,
		"Sec-Fetch-Site": "same-origin",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("same-origin status = %d, want 200", resp.StatusCode)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("server must not emit CORS headers")
	}

	// Preflight requests must not be granted CORS access.
	resp = doJSON(t, srv, http.MethodOptions, "/api/connect", "", map[string]string{"Origin": srv.URL})
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("OPTIONS response must not emit CORS headers")
	}
}

func TestBasicAuth(t *testing.T) {
	srv := newTestServer(t, &fakeBackend{}, func(c *Config) {
		c.AuthUser = "admin"
		c.AuthPass = "s3cret"
	})

	resp := doJSON(t, srv, http.MethodGet, "/api/health", "", nil)
	if resp.StatusCode != http.StatusUnauthorized || errorCode(t, resp) != "unauthorized" {
		t.Fatalf("status = %d, want 401 unauthorized", resp.StatusCode)
	}
	if resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatal("missing WWW-Authenticate header")
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/health", "", map[string]string{
		"Authorization": "Basic " + basicAuth("admin", "wrong"),
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", resp.StatusCode)
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/health", "", map[string]string{
		"Authorization": "Basic " + basicAuth("admin", "s3cret"),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid auth status = %d, want 200", resp.StatusCode)
	}

	resp = doJSON(t, srv, http.MethodGet, "/", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("static without auth status = %d, want 401", resp.StatusCode)
	}
}

func TestDisconnect(t *testing.T) {
	fake := &fakeBackend{disconnectFn: func(id string) bool { return id == "alive" }}
	srv := newTestServer(t, fake, nil)

	resp := doJSON(t, srv, http.MethodDelete, "/api/sessions/alive", "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", resp.StatusCode)
	}

	resp = doJSON(t, srv, http.MethodDelete, "/api/sessions/gone", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
		t.Fatalf("status = %d, want 404 session_not_found", resp.StatusCode)
	}
}

func TestMetadataEndpoints(t *testing.T) {
	var gotDB, gotTable string
	fake := &fakeBackend{
		tablesFn: func(_ context.Context, id, db string) ([]mysqlx.TableInfo, error) {
			gotDB = db
			return []mysqlx.TableInfo{{Name: "users", Type: "BASE TABLE", Comment: "用户"}}, nil
		},
		columnsFn: func(_ context.Context, id, db, table string) ([]mysqlx.ColumnInfo, error) {
			gotTable = table
			return []mysqlx.ColumnInfo{{Name: "id", Type: "int", Nullable: false, Key: "PRI"}}, nil
		},
	}
	srv := newTestServer(t, fake, nil)

	resp := doJSON(t, srv, http.MethodGet, "/api/sessions/s1/databases", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("databases status = %d", resp.StatusCode)
	}
	dbs := decodeBody[databasesResponse](t, resp)
	if len(dbs.Databases) != 2 || dbs.Databases[0] != "app" {
		t.Fatalf("databases = %+v", dbs.Databases)
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/s1/databases/app/tables", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tables status = %d", resp.StatusCode)
	}
	if gotDB != "app" {
		t.Fatalf("tables db = %q, want app", gotDB)
	}
	tables := decodeBody[tablesResponse](t, resp)
	if len(tables.Tables) != 1 || tables.Tables[0].Name != "users" || tables.Tables[0].Comment != "用户" {
		t.Fatalf("tables = %+v", tables.Tables)
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/s1/databases/app/tables/order%20items/columns", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("columns status = %d, code = %s", resp.StatusCode, errorCode(t, resp))
	}
	if gotTable != "order items" {
		t.Fatalf("columns table = %q, want decoded 'order items'", gotTable)
	}
	cols := decodeBody[columnsResponse](t, resp)
	if len(cols.Columns) != 1 || cols.Columns[0].Name != "id" || cols.Columns[0].Key != "PRI" {
		t.Fatalf("columns = %+v", cols.Columns)
	}
}

func TestMetadataNullListsAndErrors(t *testing.T) {
	fake := &fakeBackend{
		databasesFn: func(context.Context, string) ([]string, error) { return nil, nil },
	}
	srv := newTestServer(t, fake, nil)
	resp := doJSON(t, srv, http.MethodGet, "/api/sessions/s1/databases", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if raw := readAllString(t, resp); !strings.Contains(raw, `"databases":[]`) {
		t.Fatalf("nil list must encode as [], got %s", raw)
	}

	fake.databasesFn = func(context.Context, string) ([]string, error) { return nil, mysqlx.ErrSessionNotFound }
	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/missing/databases", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
		t.Fatalf("status = %d, want 404 session_not_found", resp.StatusCode)
	}
}

func TestQuerySuccess(t *testing.T) {
	var gotReq mysqlx.QueryRequest
	var gotReadOnly bool
	fake := &fakeBackend{queryFn: func(_ context.Context, id string, req mysqlx.QueryRequest, readOnly bool) (mysqlx.QueryResult, error) {
		gotReq = req
		gotReadOnly = readOnly
		return mysqlx.QueryResult{
			Columns:       []mysqlx.ColumnMeta{{Name: "n", Type: "BIGINT"}, {Name: "empty", Type: "NULL"}, {Name: "txt", Type: "VARCHAR"}},
			Rows:          [][]any{{"9007199254740993", nil, "<b>&中文"}},
			RowCount:      1,
			Truncated:     true,
			DurationMs:    12.5,
			StatementType: mysqlx.StatementQuery,
		}, nil
	}}
	srv := newTestServer(t, fake, func(c *Config) { c.ReadOnly = true })

	resp := doJSON(t, srv, http.MethodPost, "/api/sessions/s1/query", `{"sql":"  SELECT 1  ","database":" app "}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, code = %s", resp.StatusCode, errorCode(t, resp))
	}
	raw := readAllString(t, resp)
	if !strings.Contains(raw, `"<b>&中文"`) {
		t.Fatalf("expected unescaped UTF-8/HTML chars in response, got %s", raw)
	}
	var res mysqlx.QueryResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != "9007199254740993" || res.Rows[0][1] != nil || res.Rows[0][2] != "<b>&中文" {
		t.Fatalf("unexpected rows: %#v", res.Rows)
	}
	if !res.Truncated || res.RowCount != 1 || res.DurationMs != 12.5 || res.StatementType != mysqlx.StatementQuery {
		t.Fatalf("unexpected result metadata: %+v", res)
	}
	if gotReq.SQL != "SELECT 1" || gotReq.Database != "app" || !gotReadOnly {
		t.Fatalf("backend got req=%+v readOnly=%v", gotReq, gotReadOnly)
	}
}

func TestQueryValidationAndErrors(t *testing.T) {
	t.Run("empty sql", func(t *testing.T) {
		fake := &fakeBackend{queryFn: func(context.Context, string, mysqlx.QueryRequest, bool) (mysqlx.QueryResult, error) {
			t.Fatal("backend must not be called for empty SQL")
			return mysqlx.QueryResult{}, nil
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/sessions/s1/query", `{"sql":"   "}`, nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "empty_sql" {
			t.Fatalf("status = %d, want 400 empty_sql", resp.StatusCode)
		}
	})

	t.Run("sql too long", func(t *testing.T) {
		srv := newTestServer(t, &fakeBackend{}, func(c *Config) { c.MaxSQLLength = 10 })
		resp := doJSON(t, srv, http.MethodPost, "/api/sessions/s1/query", `{"sql":"SELECT 123456"}`, nil)
		if resp.StatusCode != http.StatusRequestEntityTooLarge || errorCode(t, resp) != "sql_too_long" {
			t.Fatalf("status = %d, want 413 sql_too_long", resp.StatusCode)
		}
	})

	t.Run("read only", func(t *testing.T) {
		fake := &fakeBackend{queryFn: func(_ context.Context, _ string, _ mysqlx.QueryRequest, readOnly bool) (mysqlx.QueryResult, error) {
			if !readOnly {
				t.Fatal("expected readOnly flag to be true")
			}
			return mysqlx.QueryResult{}, mysqlx.ErrReadOnly
		}}
		srv := newTestServer(t, fake, func(c *Config) { c.ReadOnly = true })
		resp := doJSON(t, srv, http.MethodPost, "/api/sessions/s1/query", `{"sql":"DELETE FROM t"}`, nil)
		if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "read_only" {
			t.Fatalf("status = %d, want 403 read_only", resp.StatusCode)
		}
	})

	t.Run("mysql error", func(t *testing.T) {
		fake := &fakeBackend{queryFn: func(context.Context, string, mysqlx.QueryRequest, bool) (mysqlx.QueryResult, error) {
			return mysqlx.QueryResult{}, &QueryErrorForTest{err: &mysql.MySQLError{Number: 1064, Message: "syntax error"}}
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/sessions/s1/query", `{"sql":"SELECT FROM"}`, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", resp.StatusCode)
		}
		env := decodeBody[errorEnvelope](t, resp)
		if env.Error.Code != "mysql_error" || env.Error.MySQLCode != 1064 || env.Error.Message != "syntax error" {
			t.Fatalf("unexpected error: %+v", env.Error)
		}
	})

	t.Run("session missing", func(t *testing.T) {
		fake := &fakeBackend{queryFn: func(context.Context, string, mysqlx.QueryRequest, bool) (mysqlx.QueryResult, error) {
			return mysqlx.QueryResult{}, mysqlx.ErrSessionNotFound
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/sessions/nope/query", `{"sql":"SELECT 1"}`, nil)
		if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
			t.Fatalf("status = %d, want 404 session_not_found", resp.StatusCode)
		}
	})

	t.Run("query timeout", func(t *testing.T) {
		fake := &fakeBackend{queryFn: func(ctx context.Context, _ string, _ mysqlx.QueryRequest, _ bool) (mysqlx.QueryResult, error) {
			<-ctx.Done()
			return mysqlx.QueryResult{}, ctx.Err()
		}}
		srv := newTestServer(t, fake, func(c *Config) { c.QueryTimeout = 20 * time.Millisecond })
		resp := doJSON(t, srv, http.MethodPost, "/api/sessions/s1/query", `{"sql":"SELECT SLEEP(1)"}`, nil)
		if resp.StatusCode != http.StatusGatewayTimeout || errorCode(t, resp) != "query_timeout" {
			t.Fatalf("status = %d, want 504 query_timeout", resp.StatusCode)
		}
	})

	t.Run("client canceled", func(t *testing.T) {
		fake := &fakeBackend{queryFn: func(ctx context.Context, _ string, _ mysqlx.QueryRequest, _ bool) (mysqlx.QueryResult, error) {
			<-ctx.Done()
			return mysqlx.QueryResult{}, ctx.Err()
		}}
		reqCtx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/s1/query", strings.NewReader(`{"sql":"SELECT SLEEP(1)"}`)).WithContext(reqCtx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		New(Config{MySQL: fake, MaxSQLLength: 1024}).Handler().ServeHTTP(rec, req)
		if rec.Code != 499 || !strings.Contains(rec.Body.String(), `"query_canceled"`) {
			t.Fatalf("status = %d body = %s, want 499 query_canceled", rec.Code, rec.Body.String())
		}
	})

	t.Run("internal error hides detail", func(t *testing.T) {
		fake := &fakeBackend{queryFn: func(context.Context, string, mysqlx.QueryRequest, bool) (mysqlx.QueryResult, error) {
			return mysqlx.QueryResult{}, errors.New("super secret internal detail")
		}}
		srv := newTestServer(t, fake, nil)
		resp := doJSON(t, srv, http.MethodPost, "/api/sessions/s1/query", `{"sql":"SELECT 1"}`, nil)
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", resp.StatusCode)
		}
		raw := readAllString(t, resp)
		if strings.Contains(raw, "super secret internal detail") || !strings.Contains(raw, `"internal_error"`) {
			t.Fatalf("unexpected body: %s", raw)
		}
	})
}

func TestAPINotFoundJSON(t *testing.T) {
	srv := newTestServer(t, &fakeBackend{}, nil)
	resp := doJSON(t, srv, http.MethodGet, "/api/unknown", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "not_found" {
		t.Fatalf("status = %d, want 404 not_found", resp.StatusCode)
	}
}

func TestPanicRecovery(t *testing.T) {
	fake := &fakeBackend{databasesFn: func(context.Context, string) ([]string, error) {
		panic("boom")
	}}
	srv := newTestServer(t, fake, nil)
	resp := doJSON(t, srv, http.MethodGet, "/api/sessions/s1/databases", "", nil)
	if resp.StatusCode != http.StatusInternalServerError || errorCode(t, resp) != "internal_error" {
		t.Fatalf("status = %d, want 500 internal_error", resp.StatusCode)
	}
}

func TestRoutines(t *testing.T) {
	var gotID, gotDB string
	fake := &fakeBackend{
		routinesFn: func(_ context.Context, id, db string) ([]mysqlx.RoutineInfo, error) {
			gotID, gotDB = id, db
			return []mysqlx.RoutineInfo{
				{Name: "rebuild_cache", Type: "PROCEDURE", Comment: "刷新缓存"},
				{Name: "order_total", Type: "FUNCTION", Returns: "decimal(10,2)"},
			}, nil
		},
	}
	srv := newTestServer(t, fake, nil)
	resp := doJSON(t, srv, http.MethodGet, "/api/sessions/s1/databases/app/routines", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("routines status = %d, code = %s", resp.StatusCode, errorCode(t, resp))
	}
	if gotID != "s1" || gotDB != "app" {
		t.Fatalf("routines called with id=%q db=%q", gotID, gotDB)
	}
	body := decodeBody[routinesResponse](t, resp)
	if len(body.Routines) != 2 || body.Routines[0].Type != "PROCEDURE" || body.Routines[1].Returns != "decimal(10,2)" {
		t.Fatalf("routines = %+v", body.Routines)
	}

	fake.routinesFn = func(context.Context, string, string) ([]mysqlx.RoutineInfo, error) { return nil, nil }
	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/s1/databases/app/routines", "", nil)
	if raw := readAllString(t, resp); !strings.Contains(raw, `"routines":[]`) {
		t.Fatalf("nil list must encode as [], got %s", raw)
	}

	fake.routinesFn = func(context.Context, string, string) ([]mysqlx.RoutineInfo, error) {
		return nil, mysqlx.ErrSessionNotFound
	}
	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/missing/databases/app/routines", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
		t.Fatalf("status = %d, code = %s", resp.StatusCode, errorCode(t, resp))
	}
}

type QueryErrorForTest struct{ err error }

func (e *QueryErrorForTest) Error() string { return e.err.Error() }
func (e *QueryErrorForTest) Unwrap() error { return e.err }

func readAllString(t *testing.T, resp *http.Response) string {
	t.Helper()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(data)
}

func basicAuth(user, pass string) string {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth(user, pass)
	return strings.TrimPrefix(req.Header.Get("Authorization"), "Basic ")
}
