package httpapi

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"sqlclient/internal/dbx"
	"sqlclient/internal/redisx"
)

// TestRedisEndToEndWithManager wires the real HTTP server and Redis manager to
// a miniredis instance to cover connect, query, metadata, key browsing and
// disconnect end to end.
func TestRedisEndToEndWithManager(t *testing.T) {
	mr := miniredis.RunT(t)
	host, portText, err := net.SplitHostPort(mr.Addr())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}

	mgr := redisx.NewManager(redisx.ManagerOptions{MaxRows: 10})
	t.Cleanup(mgr.CloseAll)
	srv := newRedisTestServer(t, nil, mgr, nil)

	connectBody := fmt.Sprintf(`{"kind":"redis","host":%q,"port":%d}`, host, port)
	resp := doJSON(t, srv, http.MethodPost, "/api/connect", connectBody, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connect status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	raw := readAllString(t, resp)
	var info dbx.SessionInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatalf("decode connect: %v", err)
	}
	if info.SessionID == "" || info.Kind != dbx.KindRedis || info.Database != "db0" {
		t.Fatalf("unexpected session info: %+v", info)
	}
	sid := info.SessionID

	resp = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/query", `{"sql":"SET alpha hello"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SET status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	resp = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/query", `{"sql":"GET alpha","database":"db0"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	result := decodeBody[dbx.QueryResult](t, resp)
	if result.RowCount != 1 || len(result.Rows) != 1 || result.Rows[0][0] != "hello" || result.Database != "db0" {
		t.Fatalf("GET result = %+v", result)
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/databases", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("databases status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	dbs := decodeBody[databasesResponse](t, resp)
	if len(dbs.Databases) == 0 || dbs.Databases[0] != "db0" {
		t.Fatalf("databases = %+v", dbs.Databases)
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/redis/keys?db=db0", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("keys status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	page := decodeBody[dbx.KeyPage](t, resp)
	found := false
	for _, key := range page.Keys {
		if key.Key == "alpha" && key.Type == "string" && key.TTL == -1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("alpha key missing from page: %+v", page)
	}

	resp = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid, "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("disconnect status = %d", resp.StatusCode)
	}
	resp = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/query", `{"sql":"PING"}`, nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "session_not_found" {
		t.Fatalf("query after disconnect status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
}
