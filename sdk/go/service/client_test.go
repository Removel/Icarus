package service_test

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

func newService(t *testing.T, cfg service.Config) *service.Service {
	t.Helper()
	app, err := service.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func TestReportEvent(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/event-api/events" || r.Header.Get("Authorization") != "Bearer sk_self" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("wrong event endpoint or service identity")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["sender"] != "meter" || body["content"] != "hot" || body["priority"] != "urgent" || body["metadata"].(map[string]any)["room"] != "A" || body["service_id"] != nil {
			t.Error("invalid observation", body)
		}
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, `{"code":0,"data":{"event_id":"event-1"}}`)
		case 2:
			io.WriteString(w, `{"data":{"event_id":"not-confirmed"}}`)
		case 3:
			io.WriteString(w, `{"code":100006,"message":"private","data":{"event_id":"rejected"}}`)
		case 4:
			io.WriteString(w, `{"code":0,"data":{}}`)
		case 5:
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		default:
			t.Error("unexpected retry or redirect")
		}
	}))
	defer backend.Close()
	app := newService(t, service.Config{EventsURL: backend.URL + "/event-api/", ServiceKey: "sk_self", AgentKey: "ak_tools", UserKey: "uk_user"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := app.Heartbeat(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("starting heartbeats without ServicesURL should fail immediately")
	}
	event := service.Event{Sender: "meter", Content: "hot", Priority: service.Urgent, Metadata: map[string]string{"room": "A"}}
	if id, err := app.ReportEvent(context.Background(), event); err != nil || id != "event-1" {
		t.Fatalf("missing acknowledgement: %q %v", id, err)
	}
	for i := int32(2); i <= 5; i++ {
		id, err := app.ReportEvent(context.Background(), event)
		if err == nil || id != "" || strings.Contains(err.Error(), "private") || calls.Load() != i {
			t.Fatalf("request %d: unconfirmed observation: %q %v", i, id, err)
		}
	}
}

func TestHeartbeat(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer sk_self" {
			t.Error("missing service identity")
		}
		body, _ := io.ReadAll(r.Body)
		n := calls.Add(1)
		if n <= 2 {
			if r.URL.Path != "/services/status" || string(body) != `{"capabilities":[]}` {
				t.Errorf("bad status: %s %s", r.URL.Path, body)
			}
			if n == 1 {
				io.WriteString(w, `{"code":900002,"data":null}`)
				return
			}
			cancel() // cancel an in-flight report
		} else if n != 3 || r.URL.Path != "/services/offline" || string(body) != "{}" {
			t.Errorf("unexpected shutdown request: %s %s", r.URL.Path, body)
		}
		io.WriteString(w, `{"code":0,"data":null}`)
	}))
	defer backend.Close()
	app := newService(t, service.Config{ServicesURL: backend.URL + "/", ServiceKey: "sk_self", HeartbeatInterval: 10 * time.Millisecond})
	if err := app.Heartbeat(ctx); err != nil || calls.Load() != 3 {
		t.Fatalf("expected status, retry and independent offline: %d calls, %v", calls.Load(), err)
	}
}

func TestConfig(t *testing.T) {
	for _, cfg := range []service.Config{
		{ServicesURL: "http://localhost"},
		{ServicesURL: "http://secret@localhost", ServiceKey: "sk_secret"},
		{ServicesURL: "http://localhost", ServiceKey: "sk_secret", EventsURL: "bad"},
		{ServicesURL: "http://localhost", ServiceKey: "sk_secret", HeartbeatInterval: -time.Second},
		{ServicesURL: "http://localhost", ServiceKey: "sk_secret", AgentKey: "same_secret", UserKey: "same_secret"},
		{ServicesURL: "http://localhost", ServiceKey: "sk_secret", AgentKey: "sk_secret"},
		{ServicesURL: "http://localhost", ServiceKey: "sk_secret", UserKey: " "},
	} {
		if _, err := service.New(cfg); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid config not rejected safely: %v", err)
		}
	}
}
