// Package service connects an independently deployed Go service to Icarus.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Config is supplied by the host application. Only ServicesURL and ServiceKey
// are required for a service that just reports its presence.
type Config struct {
	ServicesURL       string
	EventsURL         string
	ServiceKey        string
	AgentKey          string
	UserKey           string
	ListenAddr        string
	HeartbeatInterval time.Duration
	RequestTimeout    time.Duration // outbound requests, not tool execution
}

type capability struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// Service owns one registered service's connection to Backend.
type Service struct {
	cfg          Config
	client       *http.Client
	mu           sync.Mutex
	frozen       bool
	tools        map[string]ToolDefinition
	capabilities []capability
	users        *http.ServeMux
}

var (
	errFrozen             = errors.New("registration is closed")
	errMissingServicesURL = errors.New("heartbeats require ServicesURL")
)

func (s *Service) freeze() {
	s.mu.Lock()
	s.frozen = true
	s.mu.Unlock()
}

// New checks settings locally. It neither registers a new identity nor makes a request.
func New(cfg Config) (*Service, error) {
	if cfg.ServicesURL == "" && cfg.EventsURL == "" {
		return nil, errors.New("missing ServicesURL or EventsURL")
	}
	if cfg.ServicesURL != "" && !validURL(cfg.ServicesURL) {
		return nil, errors.New("invalid ServicesURL")
	}
	if cfg.EventsURL != "" && !validURL(cfg.EventsURL) {
		return nil, errors.New("invalid EventsURL")
	}
	if strings.TrimSpace(cfg.ServiceKey) == "" {
		return nil, errors.New("missing ServiceKey")
	}
	if cfg.AgentKey == cfg.ServiceKey || cfg.UserKey == cfg.ServiceKey || (cfg.UserKey != "" && cfg.UserKey == cfg.AgentKey) {
		return nil, errors.New("ServiceKey, AgentKey and UserKey must be distinct")
	}
	for _, key := range []string{cfg.ServiceKey, cfg.AgentKey, cfg.UserKey} {
		if strings.ContainsAny(key, " \r\n\t") {
			return nil, errors.New("credentials cannot contain whitespace")
		}
	}
	if cfg.RequestTimeout < 0 || cfg.HeartbeatInterval < 0 {
		return nil, errors.New("RequestTimeout and HeartbeatInterval must not be negative")
	}
	if cfg.RequestTimeout == 0 {
		cfg.RequestTimeout = 5 * time.Second
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = 30 * time.Second
	}
	cfg.ServicesURL = strings.TrimRight(cfg.ServicesURL, "/")
	cfg.EventsURL = strings.TrimRight(cfg.EventsURL, "/")
	return &Service{
		cfg: cfg,
		client: &http.Client{
			Timeout:       cfg.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		tools:        make(map[string]ToolDefinition),
		capabilities: []capability{},
	}, nil
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#")
}

// Heartbeat reports immediately, then periodically until ctx is cancelled.
// Embedded hosts call it once their HTTP server is ready. Run calls it automatically.
func (s *Service) Heartbeat(ctx context.Context) error {
	if s.cfg.ServicesURL == "" {
		return errMissingServicesURL
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.freeze()
	status := struct {
		Capabilities []capability `json:"capabilities"`
	}{s.capabilities}
	ticker := time.NewTicker(s.cfg.HeartbeatInterval)
	defer ticker.Stop()
	// Finish the in-flight request (bounded by RequestTimeout) before going offline.
	requests := context.WithoutCancel(ctx)
	for ctx.Err() == nil {
		if _, err := s.post(requests, s.cfg.ServicesURL+"/services/status", status); err != nil {
			slog.Warn("Icarus heartbeat failed", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	offline, cancel := context.WithTimeout(requests, 5*time.Second)
	defer cancel()
	_, err := s.post(offline, s.cfg.ServicesURL+"/services/offline", struct{}{})
	return err
}
