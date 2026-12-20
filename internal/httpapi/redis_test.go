package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"sqlclient/internal/dbx"
	"sqlclient/internal/mysqlx"
	"sqlclient/internal/redisx"
)

type fakeRedisBackend struct {
	connectFn    func(ctx context.Context, cfg dbx.ConnConfig) (dbx.SessionInfo, error)
	disconnectFn func(id string) bool
	databasesFn  func(ctx context.Context, id string) ([]string, error)
	queryFn      func(ctx context.Context, id string, req dbx.QueryRequest, readOnly bool) (dbx.QueryResult, error)
	keysFn       func(ctx context.Context, id, db string, cursor uint64, match string, count int64) (dbx.KeyPage, error)

	closedAll bool
}

func (f *fakeRedisBackend) Connect(ctx context.Context, cfg dbx.ConnConfig) (dbx.SessionInfo, error) {
	if f.connectFn != nil {
		return f.connectFn(ctx, cfg)
	}
	return dbx.SessionInfo{SessionID: "r1", Kind: dbx.KindRedis, ServerVersion: "7.2-test", Database: "db0"}, nil
}

func (f *fakeRedisBackend) Disconnect(id string) bool {
	if f.disconnectFn != nil {
		return f.disconnectFn(id)
	}
	return id == "r1"
}

func (f *fakeRedisBackend) Databases(ctx context.Context, id string) ([]string, error) {
	if f.databasesFn != nil {
		return f.databasesFn(ctx, id)
	}
	return []string{"db0", "db1"}, nil
}

func (f *fakeRedisBackend) Query(ctx context.Context, id string, req dbx.QueryRequest, readOnly bool) (dbx.QueryResult, error) {
	if f.queryFn != nil {
		return f.queryFn(ctx, id, req, readOnly)
	}
	return dbx.QueryResult{
		Columns:       []dbx.ColumnMeta{{Name: "value", Type: "string"}},
		Rows:          [][]any{{"bar"}},
		RowCount:      1,
		DurationMs:    0.5,
		StatementType: dbx.StatementQuery,
		Database:      "db0",
	}, nil
}

func (f *fakeRedisBackend) Keys(ctx context.Context, id, db string, cursor uint64, match string, count int64) (dbx.KeyPage, error) {
	if f.keysFn != nil {
		return f.keysFn(ctx, id, db, cursor, match, count)
	}
	return dbx.KeyPage{
		Keys:   []dbx.KeyInfo{{Key: "user:1", Type: "string", TTL: -1}},
		Cursor: 7,
		Done:   false,
	}, nil
}

func (f *fakeRedisBackend) CloseAll() { f.closedAll = true }

var _ dbx.KeyBackend = (*fakeRedisBackend)(nil)

func newRedisTestServer(t *testing.T, mysql mysqlx.Backend, redis dbx.KeyBackend, mutate func(*Config)) *httptest.Server {
	t.Helper()
	cfg := Config{
		MySQL:          mysql,
		Redis:          redis,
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

func TestRedisConnectAndQueryRouting(t *testing.T) {
	var gotCfg dbx.ConnConfig
	var gotQueryID string
	var gotReq dbx.QueryRequest
	var gotReadOnly bool
	redis := &fakeRedisBackend{
		connectFn: func(_ context.Context, cfg dbx.ConnConfig) (dbx.SessionInfo, error) {
			gotCfg = cfg
			return dbx.SessionInfo{SessionID: "r-123", Kind: dbx.KindRedis, ServerVersion: "7.2.0", Database: "db2"}, nil
		},
		queryFn: func(_ context.Context, id string, req dbx.QueryRequest, readOnly bool) (dbx.QueryResult, error) {
			gotQueryID = id
			gotReq = req
			gotReadOnly = readOnly
			return dbx.QueryResult{
				Columns:       []dbx.ColumnMeta{{Name: "value", Type: "string"}},
				Rows:          [][]any{{"bar"}},
				RowCount:      1,
				DurationMs:    0.25,
				StatementType: dbx.StatementQuery,
				Database:      req.Database,
			}, nil
		},
	}
	mysql := &fakeBackend{
		connectFn: func(context.Context, mysqlx.ConnConfig) (mysqlx.SessionInfo, error) {
			t.Fatal("MySQL backend must not be used for a Redis connect")
			return mysqlx.SessionInfo{}, nil
		},
		queryFn: func(context.Context, string, mysqlx.QueryRequest, bool) (mysqlx.QueryResult, error) {
			return mysqlx.QueryResult{}, dbx.ErrSessionNotFound
		},
	}
	srv := newRedisTestServer(t, mysql, redis, func(c *Config) { c.ReadOnly = true })

	resp := doJSON(t, srv, http.MethodPost, "/api/connect",
		`{"kind":"redis","host":"cache.local","port":6379,"password":"s3cret","database":"2"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connect status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	raw := readAllString(t, resp)
	if strings.Contains(raw, "s3cret") {
		t.Fatalf("connect response leaked password")
	}
	var info dbx.SessionInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatalf("decode connect: %v", err)
	}
	if info.Kind != dbx.KindRedis || info.SessionID != "r-123" || info.Database != "db2" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if gotCfg.Kind != dbx.KindRedis || gotCfg.Host != "cache.local" || gotCfg.Port != 6379 ||
		gotCfg.Password != "s3cret" || gotCfg.Database != "2" || gotCfg.TLS != "false" {
		t.Fatalf("Redis backend received unexpected config: %+v", gotCfg)
	}

	resp = doJSON(t, srv, http.MethodPost, "/api/sessions/r-123/query",
		`{"sql":"GET k","database":"db1"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("query status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	if gotQueryID != "r-123" || gotReq.SQL != "GET k" || gotReq.Database != "db1" || !gotReadOnly {
		t.Fatalf("Redis Query args = id:%q req:%+v readOnly:%v", gotQueryID, gotReq, gotReadOnly)
	}
	res := decodeBody[dbx.QueryResult](t, resp)
	if res.RowCount != 1 || len(res.Rows) != 1 || res.Rows[0][0] != "bar" {
		t.Fatalf("unexpected query result: %+v", res)
	}
}

func TestRedisConnectValidationAndErrors(t *testing.T) {
	srv := newRedisTestServer(t, &fakeBackend{}, &fakeRedisBackend{}, nil)

	resp := doJSON(t, srv, http.MethodPost, "/api/connect", `{"kind":"mongo","host":"127.0.0.1","user":"u"}`, nil)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_request" {
		t.Fatalf("unknown kind status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}

	noRedis := newRedisTestServer(t, &fakeBackend{}, nil, nil)
	resp = doJSON(t, noRedis, http.MethodPost, "/api/connect", `{"kind":"redis","host":"127.0.0.1"}`, nil)
	if resp.StatusCode != http.StatusServiceUnavailable || errorCode(t, resp) != "backend_unavailable" {
		t.Fatalf("missing redis backend status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}

	replyErr := newRedisTestServer(t, &fakeBackend{}, &fakeRedisBackend{
		connectFn: func(context.Context, dbx.ConnConfig) (dbx.SessionInfo, error) {
			return dbx.SessionInfo{}, &redisx.ReplyError{Message: "WRONGPASS invalid username-password pair"}
		},
	}, nil)
	resp = doJSON(t, replyErr, http.MethodPost, "/api/connect", `{"kind":"redis","host":"127.0.0.1","password":"bad"}`, nil)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "redis_error" {
		t.Fatalf("redis auth error status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}

	dialErr := newRedisTestServer(t, &fakeBackend{}, &fakeRedisBackend{
		connectFn: func(context.Context, dbx.ConnConfig) (dbx.SessionInfo, error) {
			return dbx.SessionInfo{}, &dbx.DialError{Kind: "Redis", Err: errors.New("connection refused")}
		},
	}, nil)
	resp = doJSON(t, dialErr, http.MethodPost, "/api/connect", `{"kind":"redis","host":"127.0.0.1"}`, nil)
	if resp.StatusCode != http.StatusBadGateway || errorCode(t, resp) != "connect_failed" {
		t.Fatalf("redis dial error status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
}

func TestRedisQueryErrorMapping(t *testing.T) {
	redis := &fakeRedisBackend{
		queryFn: func(context.Context, string, dbx.QueryRequest, bool) (dbx.QueryResult, error) {
			return dbx.QueryResult{}, &redisx.ReplyError{Message: "ERR wrong number of arguments for 'get' command"}
		},
	}
	srv := newRedisTestServer(t, nil, redis, nil)
	resp := doJSON(t, srv, http.MethodPost, "/api/sessions/r1/query", `{"sql":"GET"}`, nil)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "redis_error" {
		t.Fatalf("reply error status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}

	missing := newRedisTestServer(t, nil, &fakeRedisBackend{
		queryFn: func(context.Context, string, dbx.QueryRequest, bool) (dbx.QueryResult, error) {
			return dbx.QueryResult{}, dbx.ErrSessionNotFound
		},
	}, nil)
	resp = doJSON(t, missing, http.MethodPost, "/api/sessions/nope/query", `{"sql":"PING"}`, nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
		t.Fatalf("missing session status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
}

func TestRedisDatabasesAndDisconnect(t *testing.T) {
	mysql := &fakeBackend{
		databasesFn: func(context.Context, string) ([]string, error) {
			return nil, dbx.ErrSessionNotFound
		},
		disconnectFn: func(string) bool { return false },
	}
	disconnected := false
	redis := &fakeRedisBackend{
		databasesFn: func(_ context.Context, id string) ([]string, error) {
			if id != "r1" {
				return nil, dbx.ErrSessionNotFound
			}
			return []string{"db0", "db1"}, nil
		},
		disconnectFn: func(id string) bool {
			if id != "r1" || disconnected {
				return false
			}
			disconnected = true
			return true
		},
	}
	srv := newRedisTestServer(t, mysql, redis, nil)

	resp := doJSON(t, srv, http.MethodGet, "/api/sessions/r1/databases", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("databases status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	body := decodeBody[databasesResponse](t, resp)
	if len(body.Databases) != 2 || body.Databases[0] != "db0" || body.Databases[1] != "db1" {
		t.Fatalf("databases = %+v", body.Databases)
	}

	resp = doJSON(t, srv, http.MethodDelete, "/api/sessions/r1", "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("disconnect status = %d", resp.StatusCode)
	}
	resp = doJSON(t, srv, http.MethodDelete, "/api/sessions/r1", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
		t.Fatalf("second disconnect status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
}

func TestRedisKeysEndpoint(t *testing.T) {
	var (
		gotID     string
		gotDB     string
		gotCursor uint64
		gotMatch  string
		gotCount  int64
	)
	redis := &fakeRedisBackend{
		keysFn: func(_ context.Context, id, db string, cursor uint64, match string, count int64) (dbx.KeyPage, error) {
			gotID, gotDB, gotCursor, gotMatch, gotCount = id, db, cursor, match, count
			return dbx.KeyPage{
				Keys:   []dbx.KeyInfo{{Key: "user:1", Type: "hash", TTL: 60}},
				Cursor: 9,
				Done:   false,
			}, nil
		},
	}
	srv := newRedisTestServer(t, nil, redis, nil)

	resp := doJSON(t, srv, http.MethodGet, "/api/sessions/r1/redis/keys?db=db1&cursor=5&match=user:*&count=20", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("keys status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	if gotID != "r1" || gotDB != "db1" || gotCursor != 5 || gotMatch != "user:*" || gotCount != 20 {
		t.Fatalf("Keys args = id:%q db:%q cursor:%d match:%q count:%d", gotID, gotDB, gotCursor, gotMatch, gotCount)
	}
	page := decodeBody[dbx.KeyPage](t, resp)
	if len(page.Keys) != 1 || page.Keys[0].Key != "user:1" || page.Keys[0].Type != "hash" ||
		page.Keys[0].TTL != 60 || page.Cursor != 9 || page.Done {
		t.Fatalf("unexpected page: %+v", page)
	}

	// Defaults are applied when parameters are missing.
	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/r1/redis/keys", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("keys default status = %d", resp.StatusCode)
	}
	if gotDB != "" || gotCursor != 0 || gotMatch != "" || gotCount != 100 {
		t.Fatalf("Keys defaults = db:%q cursor:%d match:%q count:%d", gotDB, gotCursor, gotMatch, gotCount)
	}

	for _, path := range []string{
		"/api/sessions/r1/redis/keys?cursor=abc",
		"/api/sessions/r1/redis/keys?count=0",
		"/api/sessions/r1/redis/keys?count=abc",
		"/api/sessions/r1/redis/keys?db=notadb",
		"/api/sessions/r1/redis/keys?match=" + strings.Repeat("x", 257),
	} {
		resp := doJSON(t, srv, http.MethodGet, path, "", nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_request" {
			t.Fatalf("%s: status = %d code=%s", path, resp.StatusCode, errorCode(t, resp))
		}
	}

	noRedis := newRedisTestServer(t, &fakeBackend{}, nil, nil)
	resp = doJSON(t, noRedis, http.MethodGet, "/api/sessions/r1/redis/keys", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
		t.Fatalf("no redis backend status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
}

func TestRedisKeysEndpointErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"session missing", dbx.ErrSessionNotFound, http.StatusNotFound, "session_not_found"},
		{"reply error", &redisx.ReplyError{Message: "ERR NOSCRIPT No matching script"}, http.StatusBadRequest, "redis_error"},
		{"timeout", context.DeadlineExceeded, http.StatusGatewayTimeout, "query_timeout"},
		{"canceled", context.Canceled, 499, "query_canceled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			redis := &fakeRedisBackend{
				keysFn: func(context.Context, string, string, uint64, string, int64) (dbx.KeyPage, error) {
					return dbx.KeyPage{}, tc.err
				},
			}
			srv := newRedisTestServer(t, nil, redis, nil)
			resp := doJSON(t, srv, http.MethodGet, "/api/sessions/r1/redis/keys", "", nil)
			if resp.StatusCode != tc.wantStatus || errorCode(t, resp) != tc.wantCode {
				t.Fatalf("status = %d code=%s, want %d %s", resp.StatusCode, errorCode(t, resp), tc.wantStatus, tc.wantCode)
			}
		})
	}
}
