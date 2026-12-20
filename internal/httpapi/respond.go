package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/go-sql-driver/mysql"

	"sqlclient/internal/dbx"
	"sqlclient/internal/redisx"
)

type apiError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	MySQLCode uint16 `json:"mysqlCode,omitempty"`
}

type errorEnvelope struct {
	Error apiError `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{Error: apiError{Code: code, Message: message}})
}

// decodeJSON reads exactly one JSON object, rejecting unknown fields and
// oversized bodies.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, defaultMaxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("请求体只能包含一个 JSON 对象")
	}
	return nil
}

// readJSON decodes the request body and writes an error response on failure.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := decodeJSON(w, r, dst); err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr):
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "请求体过大")
		case errors.Is(err, io.EOF):
			writeError(w, http.StatusBadRequest, "invalid_json", "请求体不能为空")
		default:
			writeError(w, http.StatusBadRequest, "invalid_json", "请求体不是有效的 JSON："+err.Error())
		}
		return false
	}
	return true
}

func (s *Server) writeBackendError(w http.ResponseWriter, err error) {
	var validationErr *dbx.ValidationError
	if errors.As(err, &validationErr) {
		writeError(w, http.StatusBadRequest, "invalid_request", validationErr.Message)
		return
	}

	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		writeJSON(w, http.StatusBadRequest, errorEnvelope{Error: apiError{
			Code:      "mysql_error",
			Message:   mysqlErr.Message,
			MySQLCode: mysqlErr.Number,
		}})
		return
	}

	var replyErr *redisx.ReplyError
	if errors.As(err, &replyErr) {
		writeError(w, http.StatusBadRequest, "redis_error", replyErr.Message)
		return
	}

	var dialErr *dbx.DialError
	if errors.As(err, &dialErr) {
		writeError(w, http.StatusBadGateway, "connect_failed", dialErr.Error())
		return
	}

	switch {
	case errors.Is(err, dbx.ErrSessionNotFound):
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
	case errors.Is(err, dbx.ErrReadOnly):
		writeError(w, http.StatusForbidden, "read_only", "只读模式不允许执行该语句")
	case errors.Is(err, dbx.ErrTooManySessions):
		writeError(w, http.StatusTooManyRequests, "too_many_sessions", "会话数量已达上限，请断开不用的连接后重试")
	case errors.Is(err, dbx.ErrEmptySQL):
		writeError(w, http.StatusBadRequest, "empty_sql", "SQL 不能为空")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "query_timeout", "查询超时")
	case errors.Is(err, context.Canceled):
		writeError(w, 499, "query_canceled", "查询已取消")
	default:
		log.Printf("internal error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "服务器内部错误")
	}
}
