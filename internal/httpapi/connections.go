package httpapi

import (
	"context"
	"errors"
	"net/http"

	"sqlclient/internal/dbx"
)

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	var cfg dbx.ConnConfig
	if !readJSON(w, r, &cfg) {
		return
	}
	cfg = cfg.Normalize()

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.ConnectTimeout)
	defer cancel()

	var backend dbx.Backend
	switch cfg.Kind {
	case dbx.KindMySQL:
		if s.cfg.MySQL == nil {
			writeError(w, http.StatusServiceUnavailable, "backend_unavailable", "MySQL 后端未启用")
			return
		}
		backend = s.cfg.MySQL
	case dbx.KindRedis:
		if s.cfg.Redis == nil {
			writeError(w, http.StatusServiceUnavailable, "backend_unavailable", "Redis 后端未启用")
			return
		}
		backend = s.cfg.Redis
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "连接类型必须是 mysql 或 redis")
		return
	}

	info, err := backend.Connect(ctx, cfg)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "connect_timeout", "连接数据库超时")
		case errors.Is(err, context.Canceled):
			writeError(w, 499, "connect_canceled", "连接已取消")
		default:
			s.writeBackendError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	if sid == "" {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	disconnected := false
	if s.cfg.MySQL != nil {
		disconnected = s.cfg.MySQL.Disconnect(sid)
	}
	if !disconnected && s.cfg.Redis != nil {
		disconnected = s.cfg.Redis.Disconnect(sid)
	}
	if !disconnected {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// queryBackend routes a query to the backend that owns sid. MySQL is tried
// first; an unknown session falls through to Redis.
func (s *Server) queryBackend(ctx context.Context, sid string, req dbx.QueryRequest, readOnly bool) (dbx.QueryResult, error) {
	if s.cfg.MySQL != nil {
		result, err := s.cfg.MySQL.Query(ctx, sid, req, readOnly)
		if !errors.Is(err, dbx.ErrSessionNotFound) {
			return result, err
		}
	}
	if s.cfg.Redis != nil {
		return s.cfg.Redis.Query(ctx, sid, req, readOnly)
	}
	return dbx.QueryResult{}, dbx.ErrSessionNotFound
}

// databasesBackend returns databases for whichever backend owns sid.
func (s *Server) databasesBackend(ctx context.Context, sid string) ([]string, error) {
	if s.cfg.MySQL != nil {
		databases, err := s.cfg.MySQL.Databases(ctx, sid)
		if !errors.Is(err, dbx.ErrSessionNotFound) {
			return databases, err
		}
	}
	if s.cfg.Redis != nil {
		return s.cfg.Redis.Databases(ctx, sid)
	}
	return nil, dbx.ErrSessionNotFound
}
