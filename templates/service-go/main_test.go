package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Removel/Icarus/sdk/go/service"
)

func TestTemplate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var events, statuses atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/services/status":
			statuses.Add(1)
			var body struct{ Capabilities []struct{ Name string } }
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Capabilities) != 1 || body.Capabilities[0].Name != "get_time" {
				t.Error("example tool not advertised")
			}
			cancel()
		case "/services/offline":
		case "/events":
			events.Add(1)
			var event service.Event
			if json.NewDecoder(r.Body).Decode(&event) != nil || event.Content != "demo" || event.Sender == "" {
				t.Error("unexpected observation")
			}
			io.WriteString(w, `{"code":0,"data":{"event_id":"demo-id"}}`)
			return
		default:
			t.Error("unexpected API call", r.URL.Path)
		}
		io.WriteString(w, `{"code":0,"data":null}`)
	}))
	defer backend.Close()
	cfg := service.Config{ServicesURL: backend.URL, EventsURL: backend.URL, ServiceKey: "sk_demo", UserKey: "uk_demo", AgentKey: "ak_demo"}
	app, err := newApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	if err := app.Heartbeat(ctx); err != nil || events.Load() != 0 || statuses.Load() != 1 {
		t.Fatalf("heartbeat should not send sample events: %v", err)
	}
	r := httptest.NewRequest("POST", "/tools/call", strings.NewReader(`{"name":"get_time","id":"abc","arguments":{"timezone":"UTC"}}`))
	r.Header.Set("Authorization", "Bearer ak_demo")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var result struct {
		Success bool
		Output  time.Time
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.Success || result.Output.IsZero() {
		t.Fatalf("get_time: %d %s", w.Code, w.Body.String())
	}
	r = httptest.NewRequest("GET", "/api/status", nil)
	r.Header.Set("Authorization", "Bearer uk_demo")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "running") {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	cfg = service.Config{EventsURL: backend.URL, ServiceKey: "sk_demo"}
	if err := run(context.Background(), cfg, "demo"); err != nil || events.Load() != 1 || statuses.Load() != 1 {
		t.Fatalf("explicit event should not start a server: %v", err)
	}
}
