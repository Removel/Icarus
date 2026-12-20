package service_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Removel/Icarus/sdk/go/service"
)

func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			cancel()
		}
		io.WriteString(w, `{"code":0,"data":null}`)
	}))
	defer backend.Close()
	cfg := service.Config{ServicesURL: backend.URL, ServiceKey: "sk_self", ListenAddr: backend.Listener.Addr().String(), UserKey: "uk_user"}
	app := newService(t, cfg)
	if err := app.HandleUser("GET /status", func(http.ResponseWriter, *http.Request) {}); err != nil {
		t.Fatal(err)
	}
	if err := app.Run(ctx); err == nil || calls.Load() != 0 {
		t.Fatal("announced a service whose port is occupied")
	}
	outbound := newService(t, cfg)
	if err := outbound.HandleUser("invalid", func(http.ResponseWriter, *http.Request) {}); err == nil {
		t.Fatal("invalid route was accepted")
	}
	if err := outbound.Run(ctx); err != nil || calls.Load() != 2 {
		t.Fatalf("outbound-only service should not bind a port: %d calls, %v", calls.Load(), err)
	}
}
