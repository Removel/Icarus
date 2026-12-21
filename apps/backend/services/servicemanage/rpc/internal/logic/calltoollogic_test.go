package logic_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestCallTool(t *testing.T) {
	client, sensor, r := statusFixture(t)
	user := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+sensor.Keys.UserKey)
	var calls atomic.Int32
	auth := make(chan string, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		auth <- req.Header.Get("Authorization")
		if req.Method != http.MethodPost || req.URL.Path != "/api/tools/call" || req.Header.Get("Content-Type") != "application/json" {
			t.Error("能力调用入口错误")
		}
		var body struct {
			ID, Name  string
			Arguments map[string]int64
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Name != "read" || body.Arguments["id"] != 9007199254740993 {
			t.Error("参数应为 JSON 对象，且不能损失整数精度")
		}
		switch body.ID {
		case "call_1":
			io.WriteString(w, `{"success":true,"output":{"n":9007199254740993},"error":null}`)
		case "call_2":
			io.WriteString(w, `{"success":false,"output":null,"error":"设备繁忙"}`)
		default:
			t.Error("调用 ID 未原样传递")
		}
	}))
	defer upstream.Close()
	created := registerToolService(t, client, user, "meter", upstream.URL+"/api/")
	id := created.Service.ServiceId
	call := &pb.CallToolRequest{ServiceId: id, ToolName: "read", Id: "call_1", Arguments: `{"id":9007199254740993}`}
	if _, err := client.CallTool(t.Context(), call); status.Code(err) != codes.Unauthenticated || calls.Load() != 0 {
		t.Fatalf("匿名请求不能触发工具：%v", err)
	}
	other := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+sensor.Keys.ServiceKey)
	if _, err := client.CallTool(other, call); status.Code(err) != codes.PermissionDenied || calls.Load() != 0 {
		t.Fatalf("普通服务不能以 Agent 身份调用：%v", err)
	}
	agent := agentContext(t, client, user)
	out, err := client.CallTool(agent, call)
	if err != nil || !out.GetSuccess() || out.Output != `{"n":9007199254740993}` || calls.Load() != 1 || <-auth != "Bearer "+created.Keys.AgentKey {
		t.Fatalf("未使用目标服务的 Agent Key 完成转发：%v", err)
	}
	call.Id = "call_2"
	out, err = client.CallTool(agent, call)
	if err != nil || out.Success || out.Error != "设备繁忙" || out.Output != "null" || calls.Load() != 2 {
		t.Fatalf("执行失败应原样返回，不应重试：%v", err)
	}
	check := func(want codes.Code) {
		t.Helper()
		if _, err := client.CallTool(agent, call); status.Code(err) != want || calls.Load() != 2 {
			t.Fatalf("应在转发前返回 %v，实际 %v", want, err)
		}
	}
	for _, arg := range []string{`{`, `[]`, `null`, `{}`, `{"id":"wrong"}`} {
		call.Arguments = arg
		check(codes.InvalidArgument)
	}
	call.Arguments = `{"id":1}`
	call.ToolName = "missing"
	check(codes.NotFound)
	call.ToolName = "read"
	call.ServiceId = sensor.Service.ServiceId
	check(codes.PermissionDenied)
	call.ServiceId = id
	r.FastForward(91 * time.Second)
	check(codes.FailedPrecondition)
	if _, err := client.UpdateService(user, &pb.UpdateServiceRequest{ServiceId: id, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	check(codes.PermissionDenied)
}

func TestCallToolTransportFailures(t *testing.T) {
	client, sensor, _ := statusFixture(t)
	user := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+sensor.Keys.UserKey)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		if req.URL.Path != "/tools/call" {
			t.Error("工具请求不应跟随重定向")
			return
		}
		var body struct{ ID string }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch body.ID {
		case "redirect":
			http.Redirect(w, req, "/elsewhere", http.StatusTemporaryRedirect)
		case "failure":
			w.WriteHeader(http.StatusInternalServerError)
		case "malformed":
			io.WriteString(w, `{}`)
		case "timeout":
			<-req.Context().Done()
		}
	}))
	defer upstream.Close()
	created := registerToolService(t, client, user, "meter", upstream.URL)
	agent := agentContext(t, client, user)
	call := &pb.CallToolRequest{ServiceId: created.Service.ServiceId, ToolName: "read", Arguments: `{"id":1}`}
	for i, id := range []string{"redirect", "failure", "malformed"} {
		call.Id = id
		if _, err := client.CallTool(agent, call); status.Code(err) != codes.Unavailable || int(calls.Load()) != i+1 {
			t.Fatalf("%s 不应重试或误报成功：%v", id, err)
		}
	}
	call.Id = "timeout"
	ctx, cancel := context.WithTimeout(agent, 200*time.Millisecond)
	defer cancel()
	if _, err := client.CallTool(ctx, call); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("调用超时应返回 DeadlineExceeded：%v", err)
	}
}
