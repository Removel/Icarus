package service_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Removel/Icarus/sdk/go/service"
)

type readInput struct {
	ID   *int64 `json:"id" jsonschema:"description=Device number"`
	Room string `json:"room,omitempty"`
}

func TestTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var report struct {
		Capabilities []struct {
			Name, Description string
			Parameters        struct {
				Type       string
				Required   []string
				Properties map[string]struct{ Type, Description string }
			}
		}
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/services/status" {
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
				t.Error(err)
			}
			cancel()
		}
		io.WriteString(w, `{"code":0,"data":null}`)
	}))
	defer backend.Close()
	app := newService(t, service.Config{ServicesURL: backend.URL, ServiceKey: "sk_self", AgentKey: "ak_tools"})
	calls := 0
	tool := service.Tool("read", "Read meter", func(ctx context.Context, in readInput) (int64, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok || service.CallID(ctx) != "call-42" {
			t.Error("missing deadline or call ID")
		}
		return *in.ID, nil
	})
	if err := app.RegisterTool(tool); err != nil {
		t.Fatal(err)
	}
	if err := app.RegisterTool(tool); err == nil {
		t.Fatal("duplicate tool registered")
	}
	if err := app.Heartbeat(ctx); err != nil {
		t.Fatal(err)
	}
	if len(report.Capabilities) != 1 {
		t.Fatal("wrong capability count")
	}
	decl := report.Capabilities[0]
	p := decl.Parameters
	if decl.Name != "read" || decl.Description != "Read meter" || p.Type != "object" || len(p.Required) != 1 || p.Required[0] != "id" || p.Properties["id"].Type != "integer" || p.Properties["id"].Description != "Device number" {
		t.Fatalf("unexpected declaration: %+v", decl)
	}
	if err := app.RegisterTool(service.Tool("late", "late", func(context.Context, readInput) (int, error) { return 1, nil })); err == nil {
		t.Fatal("registration after heartbeat would diverge from published capabilities")
	}
	h := app.Handler()
	for _, args := range []string{`{}`, `{"id":null}`, `{"id":"bad"}`, `{"id":1,"extra":true}`, `[]`} {
		if got := callTool(h, "ak_tools", "read", args); got.Code != 400 || calls != 0 {
			t.Fatalf("accepted %s: %d, calls %d", args, got.Code, calls)
		}
	}
	result := callTool(h, "ak_tools", "read", `{"id":9007199254740993}`)
	var body struct {
		Success bool
		Output  int64
	}
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &body) != nil || !body.Success || body.Output != 9007199254740993 || calls != 1 {
		t.Fatalf("integer roundtrip failed: %d %s", result.Code, result.Body.String())
	}
}

func TestToolInvalidRegistration(t *testing.T) {
	cfg := service.Config{ServicesURL: "http://localhost", ServiceKey: "sk_self"}
	read := func(context.Context, readInput) (int, error) { return 1, nil }
	if newService(t, cfg).RegisterTool(service.Tool("read", "Read", read)) == nil {
		t.Fatal("tool enabled without AgentKey")
	}
	cfg.AgentKey = "ak_tools"
	app := newService(t, cfg)
	for _, tool := range []service.ToolDefinition{
		service.Tool("read", " ", read),
		service.Tool(" read ", "Read", read),
		service.Tool("read", "Read", func(context.Context, string) (int, error) { return 1, nil }),
		service.Tool("read", "Read", func(context.Context, struct{ Bad chan int }) (int, error) { return 1, nil }),
	} {
		if err := app.RegisterTool(tool); err == nil {
			t.Fatal("accepted invalid tool")
		}
	}
}
