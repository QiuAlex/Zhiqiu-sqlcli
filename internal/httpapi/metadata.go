package httpapi

import (
	"context"
	"net/http"

	"sqlclient/internal/dbx"
)

type databasesResponse struct {
	Databases []string `json:"databases"`
}

type tablesResponse struct {
	Tables []dbx.TableInfo `json:"tables"`
}

type columnsResponse struct {
	Columns []dbx.ColumnInfo `json:"columns"`
}

type routinesResponse struct {
	Routines []dbx.RoutineInfo `json:"routines"`
}

func (s *Server) metadataContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), s.cfg.QueryTimeout)
}

func (s *Server) handleDatabases(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	if sid == "" {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	ctx, cancel := s.metadataContext(r)
	defer cancel()

	databases, err := s.databasesBackend(ctx, sid)
	if err != nil {
		s.writeBackendError(w, err)
		return
	}
	if databases == nil {
		databases = []string{}
	}
	writeJSON(w, http.StatusOK, databasesResponse{Databases: databases})
}

func (s *Server) handleTables(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	database := r.PathValue("db")
	if database == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "数据库名不能为空")
		return
	}
	if s.cfg.MySQL == nil {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	ctx, cancel := s.metadataContext(r)
	defer cancel()

	tables, err := s.cfg.MySQL.Tables(ctx, sid, database)
	if err != nil {
		s.writeBackendError(w, err)
		return
	}
	if tables == nil {
		tables = []dbx.TableInfo{}
	}
	writeJSON(w, http.StatusOK, tablesResponse{Tables: tables})
}

func (s *Server) handleColumns(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	database := r.PathValue("db")
	table := r.PathValue("table")
	if database == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "数据库名不能为空")
		return
	}
	if table == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "表名不能为空")
		return
	}
	if s.cfg.MySQL == nil {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	ctx, cancel := s.metadataContext(r)
	defer cancel()

	columns, err := s.cfg.MySQL.Columns(ctx, sid, database, table)
	if err != nil {
		s.writeBackendError(w, err)
		return
	}
	if columns == nil {
		columns = []dbx.ColumnInfo{}
	}
	writeJSON(w, http.StatusOK, columnsResponse{Columns: columns})
}

func (s *Server) handleRoutines(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	database := r.PathValue("db")
	if database == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "数据库名不能为空")
		return
	}
	if s.cfg.MySQL == nil {
		writeError(w, http.StatusNotFound, "session_not_found", "会话不存在或已过期，请重新连接")
		return
	}
	ctx, cancel := s.metadataContext(r)
	defer cancel()

	routines, err := s.cfg.MySQL.Routines(ctx, sid, database)
	if err != nil {
		s.writeBackendError(w, err)
		return
	}
	if routines == nil {
		routines = []dbx.RoutineInfo{}
	}
	writeJSON(w, http.StatusOK, routinesResponse{Routines: routines})
}
