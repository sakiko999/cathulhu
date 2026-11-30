package orchestration

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"github.com/sakiko999/cathulhu/internal/platform/ipc"
	"github.com/sakiko999/cathulhu/internal/store"
)

// IPCServer serves orchestration CLI commands over the local Named Pipe / UDS.
type IPCServer struct {
	addr     string
	engine   *Engine
	store    *store.Store
	listener net.Listener
	server   *http.Server
}

func NewIPCServer(addr string, engine *Engine, st *store.Store) *IPCServer {
	return &IPCServer{
		addr:   addr,
		engine: engine,
		store:  st,
	}
}

func (s *IPCServer) Addr() string { return s.addr }

func (s *IPCServer) Start() error {
	ln, err := ipc.Listen(s.addr)
	if err != nil {
		return err
	}
	s.listener = ln

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/spawn", s.handleSpawn)
	mux.HandleFunc("/v1/send", s.handleSend)
	mux.HandleFunc("/v1/ask", s.handleAsk)
	mux.HandleFunc("/v1/reply", s.handleReply)
	mux.HandleFunc("/v1/done", s.handleDone)
	mux.HandleFunc("/v1/status", s.handleStatus)

	s.server = &http.Server{Handler: mux}
	go func() {
		_ = s.server.Serve(ln)
	}()
	return nil
}

func (s *IPCServer) Close(ctx context.Context) error {
	if s.server != nil {
		return s.server.Shutdown(ctx)
	}
	return nil
}

func callerFromHeader(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("X-Cathulhu-Session-ID"))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *IPCServer) handleSpawn(w http.ResponseWriter, r *http.Request) {
	caller := callerFromHeader(r)
	if caller == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing X-Cathulhu-Session-ID"})
		return
	}
	var req SpawnRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res, err := s.engine.SpawnWorker(r.Context(), caller, req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *IPCServer) handleSend(w http.ResponseWriter, r *http.Request) {
	caller := callerFromHeader(r)
	if caller == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing X-Cathulhu-Session-ID"})
		return
	}
	var req struct {
		To          string `json:"to"`
		Kind        string `json:"kind"`
		Body        string `json:"body"`
		OperationID string `json:"operation_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	msg, err := s.engine.Send(r.Context(), caller, req.To, req.Kind, req.Body, req.OperationID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *IPCServer) handleAsk(w http.ResponseWriter, r *http.Request) {
	caller := callerFromHeader(r)
	if caller == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing X-Cathulhu-Session-ID"})
		return
	}
	var req struct {
		Body        string `json:"body"`
		OperationID string `json:"operation_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	msg, err := s.engine.Ask(r.Context(), caller, req.Body, req.OperationID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *IPCServer) handleReply(w http.ResponseWriter, r *http.Request) {
	caller := callerFromHeader(r)
	if caller == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing X-Cathulhu-Session-ID"})
		return
	}
	var req struct {
		MailID      string `json:"mail_id"`
		Body        string `json:"body"`
		OperationID string `json:"operation_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	msg, err := s.engine.Reply(r.Context(), caller, req.MailID, req.Body, req.OperationID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *IPCServer) handleDone(w http.ResponseWriter, r *http.Request) {
	caller := callerFromHeader(r)
	if caller == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing X-Cathulhu-Session-ID"})
		return
	}
	var req struct {
		Outcome     string `json:"outcome"`
		Summary     string `json:"summary"`
		OperationID string `json:"operation_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	msg, err := s.engine.Done(r.Context(), caller, req.Outcome, req.Summary, req.OperationID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *IPCServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	caller := callerFromHeader(r)
	if caller == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing X-Cathulhu-Session-ID"})
		return
	}
	sess, err := s.store.GetSession(caller)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	tasks, err := s.store.ListTasks(sess.WorkspaceID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id": sess.WorkspaceID,
		"session_id":   sess.ID,
		"tasks":        tasks,
	})
}
