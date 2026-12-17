package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"sqlclient/internal/mysqlx"
)

func (s *Server) handleQuery(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	if sid == "" {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	var req mysqlx.QueryRequest
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.SQL) > s.cfg.MaxSQLLength {
		writeError(w, http.StatusRequestEntityTooLarge, "sql_too_long",
			fmt.Sprintf("SQL 长度超过上限（%d 字节）", s.cfg.MaxSQLLength))
		return
	}
	req.SQL = strings.TrimSpace(req.SQL)
	req.Database = strings.TrimSpace(req.Database)
	if req.SQL == "" {
		writeError(w, http.StatusBadRequest, "empty_sql", "SQL 不能为空")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.QueryTimeout)
	defer cancel()

	result, err := s.cfg.Backend.Query(ctx, sid, req, s.cfg.ReadOnly)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "query_timeout",
				fmt.Sprintf("查询超时（超过 %s）", s.cfg.QueryTimeout))
		case errors.Is(err, context.Canceled):
			writeError(w, 499, "query_canceled", "查询已取消")
		default:
			s.writeBackendError(w, err)
		}
		return
	}
	if result.Columns == nil {
		result.Columns = []mysqlx.ColumnMeta{}
	}
	if result.Rows == nil {
		result.Rows = [][]any{}
	}
	writeJSON(w, http.StatusOK, result)
}
