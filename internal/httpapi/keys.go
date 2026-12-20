package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"sqlclient/internal/dbx"
)

// handleRedisKeys returns one SCAN page of keys for a Redis session.
//
// Query parameters: db (db0/0), cursor (unsigned int, default 0), match
// (glob pattern, default *), count (1-500, default 100).
func (s *Server) handleRedisKeys(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	if sid == "" || s.cfg.Redis == nil {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	query := r.URL.Query()

	dbName := strings.TrimSpace(query.Get("db"))
	if dbName != "" {
		if _, err := dbx.ParseRedisDB(dbName); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "Redis 数据库编号无效")
			return
		}
	}

	cursor := uint64(0)
	if raw := strings.TrimSpace(query.Get("cursor")); raw != "" {
		value, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "cursor 参数无效")
			return
		}
		cursor = value
	}

	count := int64(100)
	if raw := strings.TrimSpace(query.Get("count")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "count 参数无效")
			return
		}
		count = value
	}

	match := query.Get("match")
	if len(match) > 256 {
		writeError(w, http.StatusBadRequest, "invalid_request", "匹配模式过长")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.QueryTimeout)
	defer cancel()

	page, err := s.cfg.Redis.Keys(ctx, sid, dbName, cursor, match, count)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "query_timeout", "读取 Key 列表超时")
		case errors.Is(err, context.Canceled):
			writeError(w, 499, "query_canceled", "读取 Key 列表已取消")
		default:
			s.writeBackendError(w, err)
		}
		return
	}
	if page.Keys == nil {
		page.Keys = []dbx.KeyInfo{}
	}
	writeJSON(w, http.StatusOK, page)
}
