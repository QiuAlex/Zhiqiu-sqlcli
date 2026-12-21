// Package httpapi exposes the sqlclient web API and embedded frontend.
package httpapi

import (
	"io/fs"
	"net/http"
	"time"

	"sqlclient/internal/connstore"
	"sqlclient/internal/dbx"
	"sqlclient/internal/mysqlx"
)

const defaultMaxBodyBytes = 1 << 20 // 1 MiB

// Config configures a Server.
type Config struct {
	MySQL          mysqlx.Backend
	Redis          dbx.KeyBackend
	Connections    *connstore.Store
	StaticFS       fs.FS
	ReadOnly       bool
	AuthUser       string
	AuthPass       string
	MaxRows        int
	MaxSQLLength   int
	QueryTimeout   time.Duration
	ConnectTimeout time.Duration
}

// Server serves the JSON API and the embedded frontend.
type Server struct {
	cfg     Config
	handler http.Handler
}

// New creates a Server and builds its route table.
func New(cfg Config) *Server {
	if cfg.MaxSQLLength <= 0 {
		cfg.MaxSQLLength = 256 * 1024
	}
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = 30 * time.Second
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	if cfg.MaxRows <= 0 {
		cfg.MaxRows = 1000
	}
	s := &Server{cfg: cfg}
	s.handler = s.withMiddleware(s.routes())
	return s
}

// Handler returns the root HTTP handler with middleware applied.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/connect", s.handleConnect)
	mux.HandleFunc("DELETE /api/sessions/{sid}", s.handleDisconnect)
	mux.HandleFunc("GET /api/sessions/{sid}/databases", s.handleDatabases)
	mux.HandleFunc("GET /api/sessions/{sid}/databases/{db}/tables", s.handleTables)
	mux.HandleFunc("GET /api/sessions/{sid}/databases/{db}/tables/{table}/columns", s.handleColumns)
	mux.HandleFunc("GET /api/sessions/{sid}/databases/{db}/routines", s.handleRoutines)
	mux.HandleFunc("GET /api/sessions/{sid}/redis/keys", s.handleRedisKeys)
	mux.HandleFunc("POST /api/sessions/{sid}/query", s.handleQuery)
	mux.HandleFunc("GET /api/connections", s.handleListConnections)
	mux.HandleFunc("POST /api/connections", s.handleSaveConnection)
	mux.HandleFunc("DELETE /api/connections/{id}", s.handleDeleteConnection)
	mux.HandleFunc("GET /api/connections/{id}/password", s.handleConnectionPassword)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete, http.MethodPut, http.MethodPatch} {
		mux.HandleFunc(method+" /api/", s.handleAPINotFound)
	}

	if s.cfg.StaticFS != nil {
		mux.Handle("GET /", http.FileServer(http.FS(s.cfg.StaticFS)))
	}
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "接口不存在")
}
