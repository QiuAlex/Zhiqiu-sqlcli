package redisx

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"sqlclient/internal/dbx"
)

func redisTestConfig(t *testing.T, mr *miniredis.Miniredis, database string) dbx.ConnConfig {
	t.Helper()
	host, portText, err := net.SplitHostPort(mr.Addr())
	if err != nil {
		t.Fatalf("split addr %q: %v", mr.Addr(), err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port %q: %v", portText, err)
	}
	return dbx.ConnConfig{Kind: dbx.KindRedis, Host: host, Port: port, Database: database}
}

func connectTestSession(t *testing.T, mgr *Manager, mr *miniredis.Miniredis) dbx.SessionInfo {
	t.Helper()
	info, err := mgr.Connect(context.Background(), redisTestConfig(t, mr, ""))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return info
}

func TestManagerConnectQueryAndDisconnect(t *testing.T) {
	mr := miniredis.RunT(t)
	mgr := NewManager(ManagerOptions{MaxRows: 100})
	t.Cleanup(mgr.CloseAll)

	info := connectTestSession(t, mgr, mr)
	if info.Kind != dbx.KindRedis || info.SessionID == "" || info.Database != "db0" {
		t.Fatalf("unexpected session info: %+v", info)
	}
	ctx := context.Background()
	sid := info.SessionID

	// SET quoted key/value
	res, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: `SET "my key" "hello world"`}, false)
	if err != nil {
		t.Fatalf("SET: %v", err)
	}
	if res.RowCount != 1 || len(res.Rows) != 1 || res.Rows[0][0] != "OK" {
		t.Fatalf("SET result = %+v", res)
	}

	// GET quoted key
	res, err = mgr.Query(ctx, sid, dbx.QueryRequest{SQL: `GET "my key"`}, false)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	if res.RowCount != 1 || res.Rows[0][0] != "hello world" || res.Columns[0].Name != "value" {
		t.Fatalf("GET result = %+v", res)
	}

	// Missing key becomes NULL
	res, err = mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "GET missing"}, false)
	if err != nil {
		t.Fatalf("GET missing: %v", err)
	}
	if res.RowCount != 1 || res.Rows[0][0] != nil {
		t.Fatalf("GET missing result = %+v", res)
	}

	// HGETALL
	if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "HSET user:1 name alice"}, false); err != nil {
		t.Fatalf("HSET: %v", err)
	}
	res, err = mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "HGETALL user:1"}, false)
	if err != nil {
		t.Fatalf("HGETALL: %v", err)
	}
	if len(res.Columns) != 2 || res.Columns[0].Name != "field" || res.RowCount != 1 || res.Rows[0][0] != "name" || res.Rows[0][1] != "alice" {
		t.Fatalf("HGETALL result = %+v", res)
	}

	// Command pointing at a key of the wrong type returns a server reply error.
	_, err = mgr.Query(ctx, sid, dbx.QueryRequest{SQL: `HGET "my key" name`}, false)
	var replyErr *ReplyError
	if !errors.As(err, &replyErr) {
		t.Fatalf("wrong type error = %v, want *ReplyError", err)
	}
	if !strings.Contains(strings.ToUpper(replyErr.Message), "WRONGTYPE") {
		t.Fatalf("WRONGTYPE message = %q", replyErr.Message)
	}

	// Syntax problems are validation errors, not server calls.
	for _, sql := range []string{`SET "unclosed`, "GET a\nSET b c", "SELECT 1", "SUBSCRIBE ch"} {
		_, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: sql}, false)
		var verr *dbx.ValidationError
		if !errors.As(err, &verr) {
			t.Errorf("Query(%q) error = %v, want *ValidationError", sql, err)
		}
	}

	// Canceled context propagates.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := mgr.Query(canceled, sid, dbx.QueryRequest{SQL: `GET "my key"`}, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled query error = %v, want context.Canceled", err)
	}

	if !mgr.Disconnect(sid) {
		t.Fatal("Disconnect returned false for existing session")
	}
	if mgr.Disconnect(sid) {
		t.Fatal("second Disconnect returned true")
	}
	if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "PING"}, false); !errors.Is(err, dbx.ErrSessionNotFound) {
		t.Fatalf("query after disconnect = %v, want ErrSessionNotFound", err)
	}
}

func TestManagerReadOnly(t *testing.T) {
	mr := miniredis.RunT(t)
	mgr := NewManager(ManagerOptions{})
	t.Cleanup(mgr.CloseAll)
	info := connectTestSession(t, mgr, mr)
	ctx := context.Background()

	if _, err := mgr.Query(ctx, info.SessionID, dbx.QueryRequest{SQL: "SET k v"}, false); err != nil {
		t.Fatalf("seed SET: %v", err)
	}
	if _, err := mgr.Query(ctx, info.SessionID, dbx.QueryRequest{SQL: "SET k other"}, true); !errors.Is(err, dbx.ErrReadOnly) {
		t.Fatalf("read-only SET error = %v, want ErrReadOnly", err)
	}
	res, err := mgr.Query(ctx, info.SessionID, dbx.QueryRequest{SQL: "GET k"}, true)
	if err != nil {
		t.Fatalf("read-only GET: %v", err)
	}
	if res.Rows[0][0] != "v" {
		t.Fatalf("read-only GET result = %+v", res)
	}
}

func TestManagerTruncatesLargeReplies(t *testing.T) {
	mr := miniredis.RunT(t)
	mgr := NewManager(ManagerOptions{MaxRows: 2})
	t.Cleanup(mgr.CloseAll)
	info := connectTestSession(t, mgr, mr)
	ctx := context.Background()
	sid := info.SessionID

	if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "RPUSH list a b c d e"}, false); err != nil {
		t.Fatalf("RPUSH: %v", err)
	}
	res, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "LRANGE list 0 -1"}, false)
	if err != nil {
		t.Fatalf("LRANGE: %v", err)
	}
	if !res.Truncated || res.RowCount != 2 || len(res.Rows) != 2 {
		t.Fatalf("LRANGE = truncated:%v rows:%d %#v", res.Truncated, res.RowCount, res.Rows)
	}
}

func TestManagerDatabaseIsolation(t *testing.T) {
	mr := miniredis.RunT(t)
	mgr := NewManager(ManagerOptions{})
	t.Cleanup(mgr.CloseAll)
	info := connectTestSession(t, mgr, mr)
	ctx := context.Background()
	sid := info.SessionID

	if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "SET only-one 1", Database: "db1"}, false); err != nil {
		t.Fatalf("SET in db1: %v", err)
	}
	res, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "GET only-one", Database: "db0"}, false)
	if err != nil {
		t.Fatalf("GET in db0: %v", err)
	}
	if res.Rows[0][0] != nil || res.Database != "db0" {
		t.Fatalf("db0 should not see db1 key: %+v", res)
	}
	res, err = mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "GET only-one", Database: "db1"}, false)
	if err != nil {
		t.Fatalf("GET in db1: %v", err)
	}
	if res.Rows[0][0] != "1" || res.Database != "db1" {
		t.Fatalf("db1 GET = %+v", res)
	}
	if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "PING", Database: "notadb"}, false); err == nil {
		t.Fatal("invalid database should be rejected")
	}
}

func TestManagerKeys(t *testing.T) {
	mr := miniredis.RunT(t)
	mgr := NewManager(ManagerOptions{})
	t.Cleanup(mgr.CloseAll)
	info := connectTestSession(t, mgr, mr)
	ctx := context.Background()
	sid := info.SessionID

	for _, sql := range []string{
		"SET alpha 1",
		"SET beta 2",
		"HSET hash f v",
		"SET temp v EX 100",
	} {
		if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: sql}, false); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	page, err := mgr.Keys(ctx, sid, "db0", 0, "*", 100)
	if err != nil {
		t.Fatalf("Keys: %v", err)
	}
	if !page.Done || page.Cursor != 0 {
		t.Fatalf("expected complete scan, got cursor=%d done=%v", page.Cursor, page.Done)
	}
	found := make(map[string]dbx.KeyInfo)
	for _, key := range page.Keys {
		found[key.Key] = key
	}
	for _, name := range []string{"alpha", "beta", "hash", "temp"} {
		if _, ok := found[name]; !ok {
			t.Fatalf("key %q missing from %+v", name, page.Keys)
		}
	}
	if found["alpha"].Type != "string" || found["alpha"].TTL != -1 {
		t.Fatalf("alpha metadata = %+v", found["alpha"])
	}
	if found["hash"].Type != "hash" {
		t.Fatalf("hash metadata = %+v", found["hash"])
	}
	if found["temp"].TTL <= 0 {
		t.Fatalf("temp TTL = %d, want positive", found["temp"].TTL)
	}

	matchPage, err := mgr.Keys(ctx, sid, "db0", 0, "a*", 100)
	if err != nil {
		t.Fatalf("Keys with match: %v", err)
	}
	if len(matchPage.Keys) != 1 || matchPage.Keys[0].Key != "alpha" {
		t.Fatalf("match page = %+v", matchPage)
	}

	// Pagination: collect all keys across pages.
	for i := 0; i < 25; i++ {
		key := "page-key-" + strconv.Itoa(i)
		if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "SET " + key + " 1"}, false); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	seen := make(map[string]bool)
	cursor := uint64(0)
	for pages := 0; pages < 30; pages++ {
		p, err := mgr.Keys(ctx, sid, "db0", cursor, "page-key-*", 5)
		if err != nil {
			t.Fatalf("Keys page: %v", err)
		}
		for _, key := range p.Keys {
			seen[key.Key] = true
		}
		if p.Done {
			break
		}
		cursor = p.Cursor
	}
	if len(seen) != 25 {
		t.Fatalf("pagination collected %d keys, want 25", len(seen))
	}

	// Keys are isolated per DB.
	if _, err := mgr.Query(ctx, sid, dbx.QueryRequest{SQL: "SET db1-key 1", Database: "db1"}, false); err != nil {
		t.Fatalf("SET db1: %v", err)
	}
	db1Page, err := mgr.Keys(ctx, sid, "db1", 0, "*", 100)
	if err != nil {
		t.Fatalf("Keys db1: %v", err)
	}
	if len(db1Page.Keys) != 1 || db1Page.Keys[0].Key != "db1-key" {
		t.Fatalf("db1 keys = %+v", db1Page)
	}

	// Input validation and missing sessions.
	var verr *dbx.ValidationError
	if _, err := mgr.Keys(ctx, sid, "db0", 0, strings.Repeat("x", 257), 10); !errors.As(err, &verr) {
		t.Fatalf("long match error = %v, want *ValidationError", err)
	}
	if _, err := mgr.Keys(ctx, sid, "baddb", 0, "*", 10); !errors.As(err, &verr) {
		t.Fatalf("bad db error = %v, want *ValidationError", err)
	}
	if _, err := mgr.Keys(ctx, "missing", "db0", 0, "*", 10); !errors.Is(err, dbx.ErrSessionNotFound) {
		t.Fatalf("missing session Keys error = %v", err)
	}
}

func TestManagerDatabases(t *testing.T) {
	mr := miniredis.RunT(t)
	mgr := NewManager(ManagerOptions{})
	t.Cleanup(mgr.CloseAll)
	info := connectTestSession(t, mgr, mr)

	dbs, err := mgr.Databases(context.Background(), info.SessionID)
	if err != nil {
		t.Fatalf("Databases: %v", err)
	}
	if len(dbs) == 0 || dbs[0] != "db0" {
		t.Fatalf("Databases = %v", dbs)
	}
	if _, err := mgr.Databases(context.Background(), "missing"); !errors.Is(err, dbx.ErrSessionNotFound) {
		t.Fatalf("missing session Databases error = %v", err)
	}
}

func TestManagerSessionLimitsAndIdleReaper(t *testing.T) {
	mr := miniredis.RunT(t)
	mgr := NewManager(ManagerOptions{MaxSessions: 1, SessionIdle: 30 * time.Minute})
	t.Cleanup(mgr.CloseAll)

	info := connectTestSession(t, mgr, mr)
	if _, err := mgr.Connect(context.Background(), redisTestConfig(t, mr, "")); !errors.Is(err, dbx.ErrTooManySessions) {
		t.Fatalf("second connect error = %v, want ErrTooManySessions", err)
	}

	if closed := mgr.closeIdle(time.Now().Add(2 * time.Hour)); closed != 1 {
		t.Fatalf("closeIdle = %d, want 1", closed)
	}
	if mgr.sessionCount() != 0 {
		t.Fatalf("session count = %d, want 0", mgr.sessionCount())
	}
	if _, err := mgr.Query(context.Background(), info.SessionID, dbx.QueryRequest{SQL: "PING"}, false); !errors.Is(err, dbx.ErrSessionNotFound) {
		t.Fatalf("query after reap error = %v", err)
	}
}

func TestManagerConnectErrors(t *testing.T) {
	mgr := NewManager(ManagerOptions{})
	t.Cleanup(mgr.CloseAll)

	mr := miniredis.RunT(t)
	cfg := redisTestConfig(t, mr, "")
	mr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := mgr.Connect(ctx, cfg)
	var dialErr *dbx.DialError
	if !errors.As(err, &dialErr) {
		t.Fatalf("closed server connect error = %v, want *DialError", err)
	}

	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, err := mgr.Connect(canceled, cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled connect error = %v, want context.Canceled", err)
	}

	var verr *dbx.ValidationError
	if _, err := mgr.Connect(context.Background(), dbx.ConnConfig{Kind: dbx.KindMySQL, Host: "127.0.0.1", User: "root"}); !errors.As(err, &verr) {
		t.Fatalf("mysql kind to redis manager error = %v, want *ValidationError", err)
	}
}
