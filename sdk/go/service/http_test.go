package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Removel/Icarus/sdk/go/service"
)

func callTool(h http.Handler, key, name, args string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/tools/call", strings.NewReader(`{"id":"call-42","name":"`+name+`","arguments":`+args+`}`))
	req.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestHandler(t *testing.T) {
	cfg := service.Config{ServicesURL: "http://localhost", ServiceKey: "sk_self", AgentKey: "ak_tools", UserKey: "uk_user"}
	app := newService(t, cfg)
	var calls int
	if err := app.RegisterTool(service.Tool("ping", "Ping", func(context.Context, struct{}) (string, error) {
		calls++
		return "pong", nil
	})); err != nil {
		t.Fatal(err)
	}
	status := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }
	if err := app.HandleUser("GET /api/status", status); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	if err := app.HandleUser("GET /late", status); err == nil {
		t.Fatal("accepted late user route")
	}
	for _, key := range []string{"", "sk_self", "uk_user"} {
		if w := callTool(h, key, "ping", "{}"); w.Code != 401 || calls != 0 {
			t.Fatalf("tool authorization: %d", w.Code)
		}
	}
	if w := callTool(h, "ak_tools", "missing", "{}"); w.Code != 404 || calls != 0 {
		t.Fatal("missing tool not rejected")
	}
	for _, tc := range []struct {
		key       string
		duplicate bool
		want      int
	}{{"ak_tools", false, 401}, {"uk_user", true, 401}, {"uk_user", false, 204}} {
		r := httptest.NewRequest("GET", "/api/status", nil)
		r.Header.Set("Authorization", "Bearer "+tc.key)
		if tc.duplicate {
			r.Header.Add("Authorization", "Bearer uk_user")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("user authorization: got %d, want %d", w.Code, tc.want)
		}
	}
	cfg.UserKey = ""
	if newService(t, cfg).HandleUser("GET /api/status", status) == nil {
		t.Fatal("user route enabled without key")
	}
}

func TestHandlerToolFailures(t *testing.T) {
	app := newService(t, service.Config{ServicesURL: "http://localhost", ServiceKey: "sk_self", AgentKey: "ak_tools"})
	type input struct {
		Mode string `json:"mode"`
	}
	calls := 0
	err := app.RegisterTool(service.Tool("run", "Run", func(_ context.Context, in input) (any, error) {
		calls++
		switch in.Mode {
		case "panic":
			panic("private panic")
		case "encode":
			return make(chan int), nil
		case "large":
			return strings.Repeat("x", 4<<20), nil
		case "public":
			return nil, service.PublicError("busy")
		default:
			return "private output", errors.New("private error")
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	for n, mode := range []string{"private", "public", "panic", "encode", "large"} {
		w := callTool(h, "ak_tools", "run", `{"mode":"`+mode+`"}`)
		if calls != n+1 || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("retry or leak: %s", mode)
		}
		if mode == "private" || mode == "public" {
			var result struct {
				Success *bool
				Output  json.RawMessage
				Error   string
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Success == nil || *result.Success || string(result.Output) != "null" || result.Error == "" || (mode == "public" && result.Error != "busy") {
				t.Fatalf("expected business error: %d %s", w.Code, w.Body.String())
			}
		} else if w.Code < 500 {
			t.Fatalf("%s: expected uncertain outcome, got %d", mode, w.Code)
		}
	}
}
