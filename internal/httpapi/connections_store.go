package httpapi

import (
	"errors"
	"log"
	"net/http"

	"sqlclient/internal/connstore"
)

type connectionsResponse struct {
	Connections []connstore.View `json:"connections"`
}

func (s *Server) requireConnectionStore(w http.ResponseWriter) bool {
	if s.cfg.Connections == nil {
		writeError(w, http.StatusServiceUnavailable, "connections_unavailable", "服务端未配置连接存储")
		return false
	}
	return true
}

func (s *Server) handleListConnections(w http.ResponseWriter, _ *http.Request) {
	if !s.requireConnectionStore(w) {
		return
	}
	connections, err := s.cfg.Connections.List()
	if err != nil {
		log.Printf("list connections: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "读取保存的连接失败")
		return
	}
	if connections == nil {
		connections = []connstore.View{}
	}
	writeJSON(w, http.StatusOK, connectionsResponse{Connections: connections})
}

func (s *Server) handleSaveConnection(w http.ResponseWriter, r *http.Request) {
	if !s.requireConnectionStore(w) {
		return
	}
	var input connstore.Input
	if !readJSON(w, r, &input) {
		return
	}
	view, err := s.cfg.Connections.Save(input)
	if err != nil {
		var validationErr *connstore.ValidationError
		if errors.As(err, &validationErr) {
			writeError(w, http.StatusBadRequest, "invalid_request", validationErr.Message)
			return
		}
		// Do not log the input because it contains the MySQL password.
		log.Printf("save connection: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "保存连接配置失败")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	if !s.requireConnectionStore(w) {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusNotFound, "connection_not_found", "保存的连接不存在")
		return
	}
	deleted, err := s.cfg.Connections.Delete(id)
	if err != nil {
		log.Printf("delete connection: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "删除保存的连接失败")
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "connection_not_found", "保存的连接不存在")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleConnectionPassword(w http.ResponseWriter, r *http.Request) {
	if !s.requireConnectionStore(w) {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusNotFound, "connection_not_found", "保存的连接不存在")
		return
	}
	password, found, err := s.cfg.Connections.Password(id)
	if err != nil {
		log.Printf("read connection password: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "读取保存的密码失败")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "connection_not_found", "保存的连接不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"password": password})
}
