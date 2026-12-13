package logic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAgentStatus(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"busy", `{"status":"ready","active_tasks":2}`, "busy"},
		{"idle", `{"status":"ready","active_tasks":0,"queued_tasks":0}`, "idle"},
		{"queued", `{"status":"ready","active_tasks":0,"queued_tasks":1}`, "queued"},
		{"duplicate", `{"status":"ready","active_tasks":2,"active_tasks":0,"queued_tasks":0}`, "unknown"},
		{"negative", `{"status":"ready","active_tasks":-1}`, "unknown"},
		{"health", "", "unknown"},
		{"timeout", "", "unknown"},
		{"fallbackTimeout", "", "unknown"},
		{"redirect", "", "unknown"},
		{"invalidLocation", "", "unknown"},
		{"failed", "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" || r.Header.Get("X-I-Key") != "" {
					t.Error("探测不应带凭据")
				}
				if r.URL.Path == "/redirected" {
					t.Error("不应跟随重定向")
					return
				}
				switch tc.name {
				case "invalidLocation":
					w.Header().Set("Location", "/%zz")
					w.WriteHeader(http.StatusFound)
				case "redirect":
					http.Redirect(w, r, "/redirected", 302)
				case "failed":
					w.WriteHeader(500)
				case "timeout":
					<-r.Context().Done()
				case "health", "fallbackTimeout":
					if r.URL.Path == "/status" {
						w.WriteHeader(404)
						return
					}
					if tc.name == "fallbackTimeout" {
						<-r.Context().Done()
						return
					}
					io.WriteString(w, `{"status":"ready"}`)
				default:
					io.WriteString(w, tc.body)
				}
			}))
			defer server.Close()
			svc, s, _ := fixture(t)
			s.saved.DeviceID = uuid.NewString()
			s.saved.Endpoint = server.URL
			req := &pb.AgentRequest{DeviceId: s.saved.DeviceID}
			l := NewGetAgentStatusLogic(t.Context(), svc)
			if _, err := l.GetAgentStatus(req); status.Code(err) != codes.PermissionDenied {
				t.Fatal("未获准地址仍被探测", err)
			}
			svc.Allowed[server.URL] = true
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			got, err := NewGetAgentStatusLogic(ctx, svc).GetAgentStatus(req)
			if err != nil || got.GetWorkState() != tc.want || got.Reachable != (tc.name != "timeout") {
				t.Fatalf("状态错误 %v %v", got, err)
			}
			if tc.want == "unknown" && got.ActiveTasks != nil {
				t.Fatal("缺失或非法计数不能补零")
			}
			if tc.name == "health" && got.Runtime != "ready" {
				t.Fatal(got)
			}
		})
	}
}
