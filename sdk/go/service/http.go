package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	toolPath    = "/tools/call"
	toolTimeout = 30 * time.Second
	maxResponse = 4 << 20
)

// HandleUser registers a net/http pattern protected by the target service's UserKey.
func (s *Service) HandleUser(pattern string, handler http.HandlerFunc) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return errFrozen
	}
	if s.cfg.UserKey == "" {
		return errors.New("user routes require UserKey")
	}
	if pattern == toolPath || strings.HasSuffix(pattern, " "+toolPath) {
		return errors.New("/tools/call is reserved")
	}
	// ServeMux reports invalid or conflicting patterns by panicking.
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("invalid user route: %v", v)
		}
	}()
	mux := s.users
	if mux == nil {
		mux = http.NewServeMux()
	}
	mux.HandleFunc(pattern, handler)
	s.users = mux
	return nil
}

func authorized(r *http.Request, key string) bool {
	values := r.Header.Values("Authorization")
	if len(values) != 1 || key == "" {
		return false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	return ok && strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare([]byte(token), []byte(key)) == 1
}

// Handler freezes registration and returns the tool and user routes for an
// existing server. Start Heartbeat separately after that server is listening.
func (s *Service) Handler() http.Handler {
	s.freeze()
	tools := http.TimeoutHandler(http.HandlerFunc(s.callTool), toolTimeout, "tool timeout")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == toolPath:
			if !authorized(r, s.cfg.AgentKey) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			tools.ServeHTTP(w, r)
		case s.users == nil:
			http.NotFound(w, r)
		case !authorized(r, s.cfg.UserKey):
			w.WriteHeader(http.StatusUnauthorized)
		default:
			s.users.ServeHTTP(w, r)
		}
	})
}

type toolResult struct {
	Success bool    `json:"success"`
	Output  any     `json:"output"`
	Error   *string `json:"error"`
}

func (s *Service) callTool(w http.ResponseWriter, r *http.Request) {
	// The tool may already have taken effect. Never turn an unknown outcome into a business failure.
	defer func() {
		if recover() != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}()
	var call struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&call) != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(call.ID) == "" || strings.TrimSpace(call.Name) == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	tool, ok := s.tools[call.Name]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	output, err := tool.invoke(context.WithValue(r.Context(), callIDKey{}, call.ID), call.Arguments)
	if err == errArguments {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	result := toolResult{Success: true, Output: output}
	if err != nil {
		message := "tool execution failed"
		var public *publicError
		if errors.As(err, &public) {
			message = public.message
		}
		result = toolResult{Error: &message}
	}
	data, err := json.Marshal(result)
	if err != nil || len(data) > maxResponse {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// Run owns the listener and heartbeat until ctx is cancelled. A service without
// incoming routes only sends heartbeats and never binds a port.
func (s *Service) Run(ctx context.Context) error {
	if s.cfg.ServicesURL == "" {
		return errMissingServicesURL
	}
	handler := s.Handler()
	if len(s.tools) == 0 && s.users == nil {
		return s.Heartbeat(ctx)
	}
	addr := s.cfg.ListenAddr
	if addr == "" {
		addr = "127.0.0.1:9000"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	stopped := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		stopped <- err
		cancel()
	}()
	heartbeatErr := s.Heartbeat(ctx)
	shutdown, done := context.WithTimeout(context.Background(), toolTimeout)
	defer done()
	shutdownErr := server.Shutdown(shutdown)
	if shutdownErr != nil {
		_ = server.Close()
	}
	return errors.Join(heartbeatErr, shutdownErr, <-stopped)
}
