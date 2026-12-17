package httpapi

import (
	"context"
	"errors"
	"net/http"

	"sqlclient/internal/mysqlx"
)

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	var cfg mysqlx.ConnConfig
	if !readJSON(w, r, &cfg) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.ConnectTimeout)
	defer cancel()

	info, err := s.cfg.Backend.Connect(ctx, cfg)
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
	if sid == "" || !s.cfg.Backend.Disconnect(sid) {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
