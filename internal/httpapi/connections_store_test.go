package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sqlclient/internal/connstore"
)

func newStoreTestServer(t *testing.T, store *connstore.Store) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(New(Config{
		Backend:        &fakeBackend{},
		Connections:    store,
		MaxSQLLength:   1024,
		QueryTimeout:   time.Second,
		ConnectTimeout: time.Second,
	}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func TestConnectionsAPI(t *testing.T) {
	store, err := connstore.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	srv := newStoreTestServer(t, store)

	resp := doJSON(t, srv, http.MethodGet, "/api/connections", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	list := decodeBody[connectionsResponse](t, resp)
	if len(list.Connections) != 0 {
		t.Fatalf("expected empty list, got %+v", list.Connections)
	}

	createBody := `{"host":"db.local","port":3307,"user":"alice","password":"super-secret-value","database":"app","tls":"false","savePassword":true}`
	resp = doJSON(t, srv, http.MethodPost, "/api/connections", createBody, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	raw := readAllString(t, resp)
	if strings.Contains(raw, "super-secret-value") {
		t.Fatalf("create response leaked password: %s", raw)
	}
	var view connstore.View
	if err := json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatalf("decode view: %v", err)
	}
	if view.ID == "" || view.Label != "alice@db.local:3307 / app" || !view.HasPassword || !view.SavePassword {
		t.Fatalf("unexpected view: %+v", view)
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/connections", "", nil)
	raw = readAllString(t, resp)
	if strings.Contains(raw, "super-secret-value") {
		t.Fatalf("list response leaked password: %s", raw)
	}
	list = connectionsResponse{}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Connections) != 1 || list.Connections[0].ID != view.ID {
		t.Fatalf("unexpected list: %+v", list.Connections)
	}

	resp = doJSON(t, srv, http.MethodGet, "/api/connections/"+view.ID+"/password", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("password status = %d", resp.StatusCode)
	}
	pwdBody := decodeBody[map[string]string](t, resp)
	if pwdBody["password"] != "super-secret-value" {
		t.Fatalf("password = %q", pwdBody["password"])
	}

	resp = doJSON(t, srv, http.MethodPost, "/api/connections",
		`{"host":"db.local","port":3307,"user":"alice","password":"ignored","database":"app","tls":"false","savePassword":false}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update status = %d code=%s", resp.StatusCode, errorCode(t, resp))
	}
	resp = doJSON(t, srv, http.MethodGet, "/api/connections/"+view.ID+"/password", "", nil)
	pwdBody = decodeBody[map[string]string](t, resp)
	if pwdBody["password"] != "" {
		t.Fatalf("password after uncheck = %q, want empty", pwdBody["password"])
	}

	resp = doJSON(t, srv, http.MethodPost, "/api/connections", `{"host":"db.local","user":""}`, nil)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_request" {
		t.Fatalf("validation status = %d, want 400 invalid_request", resp.StatusCode)
	}

	resp = doJSON(t, srv, http.MethodDelete, "/api/connections/"+view.ID, "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", resp.StatusCode)
	}
	resp = doJSON(t, srv, http.MethodDelete, "/api/connections/"+view.ID, "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "connection_not_found" {
		t.Fatalf("second delete status = %d, want 404 connection_not_found", resp.StatusCode)
	}
	resp = doJSON(t, srv, http.MethodGet, "/api/connections/"+view.ID+"/password", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("password after delete status = %d, want 404", resp.StatusCode)
	}
}

func TestConnectionsAPIUnavailable(t *testing.T) {
	srv := newStoreTestServer(t, nil)
	resp := doJSON(t, srv, http.MethodGet, "/api/connections", "", nil)
	if resp.StatusCode != http.StatusServiceUnavailable || errorCode(t, resp) != "connections_unavailable" {
		t.Fatalf("status = %d, want 503 connections_unavailable", resp.StatusCode)
	}
}
