package redisx

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"sqlclient/internal/dbx"
)

// TestIntegrationRedis runs against a real Redis server when REDIS_TEST_ADDR
// is set (for example "127.0.0.1:6379"). Optional env vars: REDIS_TEST_USER,
// REDIS_TEST_PASSWORD, REDIS_TEST_DB. It is skipped otherwise.
func TestIntegrationRedis(t *testing.T) {
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("REDIS_TEST_ADDR not set")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("REDIS_TEST_ADDR %q: %v", addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("REDIS_TEST_ADDR port %q: %v", portText, err)
	}

	cfg := dbx.ConnConfig{
		Kind:     dbx.KindRedis,
		Host:     host,
		Port:     port,
		User:     os.Getenv("REDIS_TEST_USER"),
		Password: os.Getenv("REDIS_TEST_PASSWORD"),
		Database: os.Getenv("REDIS_TEST_DB"),
	}
	mgr := NewManager(ManagerOptions{MaxRows: 100})
	defer mgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := mgr.Connect(ctx, cfg)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer mgr.Disconnect(info.SessionID)
	t.Logf("connected to Redis %s (db %s)", info.ServerVersion, info.Database)

	key := "sqlclient:integration:" + strconv.FormatInt(time.Now().UnixNano(), 10)
	defer func() {
		_, _ = mgr.Query(context.Background(), info.SessionID, dbx.QueryRequest{SQL: "DEL " + key}, false)
	}()

	if _, err := mgr.Query(ctx, info.SessionID, dbx.QueryRequest{SQL: "SET " + key + " hello"}, false); err != nil {
		t.Fatalf("SET: %v", err)
	}
	res, err := mgr.Query(ctx, info.SessionID, dbx.QueryRequest{SQL: "GET " + key}, false)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	if res.RowCount != 1 || res.Rows[0][0] != "hello" {
		t.Fatalf("GET result = %+v", res)
	}
	if _, err := mgr.Query(ctx, info.SessionID, dbx.QueryRequest{SQL: "SET " + key + " x"}, true); err == nil {
		t.Fatal("read-only SET should be rejected")
	}

	page, err := mgr.Keys(ctx, info.SessionID, info.Database, 0, key, 100)
	if err != nil {
		t.Fatalf("Keys: %v", err)
	}
	if len(page.Keys) != 1 || page.Keys[0].Key != key || page.Keys[0].Type != "string" {
		t.Fatalf("Keys page = %+v", page)
	}
}
