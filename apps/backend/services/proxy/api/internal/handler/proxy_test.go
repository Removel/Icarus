package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxy"
	"golang.org/x/net/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type resolver struct {
	proxy.Proxy
	upstream string
	disabled bool
}

func (c *resolver) Resolve(ctx context.Context, in *proxy.ResolveRequest, _ ...grpc.CallOption) (*proxy.ResolveResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get("x-device-id")) != 1 || len(md.Get("authorization")) != 1 {
		return nil, status.Error(codes.Unauthenticated, "缺少凭据")
	}
	if in.Target != "mem" {
		return &proxy.ResolveResponse{Code: 200001}, nil
	}
	if c.disabled {
		return &proxy.ResolveResponse{Code: 200003}, nil
	}
	protocol := "http"
	switch in.Path {
	case "/events":
		protocol = "sse"
	case "/ws":
		protocol = "websocket"
	case "/v1/42":
	default:
		return &proxy.ResolveResponse{Code: 200002}, nil
	}
	switch md.Get("authorization")[0] {
	case "Bearer agent":
		return nil, status.Error(codes.PermissionDenied, "拒绝")
	case "Bearer down":
		return nil, status.Error(codes.Unavailable, "不可用")
	}
	return &proxy.ResolveResponse{Upstream: c.upstream, Protocol: protocol, IdentityType: "user"}, nil
}

func request(method, path, kind, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if kind != "" {
		req.Header.Set("Authorization", "Bearer "+kind)
		req.Header.Set("X-Device-ID", "device")
	}
	return req
}

func checkInternalHeaders(t *testing.T, h http.Header, key string) {
	t.Helper()
	if len(h.Values("X-I-Key")) != 1 || h.Get("X-I-Key") != key || len(h.Values("X-I-Type")) != 1 || h.Get("X-I-Type") != "user" {
		t.Error("上游未收到唯一的目标密钥和认证身份")
	}
	for _, name := range []string{"Authorization", "X-Device-ID", "X-Icarus-Identity-Type"} {
		if len(h.Values(name)) != 0 {
			t.Errorf("不应转发 %s", name)
		}
	}
}

func TestProxyHTTP(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.RequestURI != "/v1/42?a=1&a=2" || string(b) != "data" {
			t.Errorf("上游请求不符：%s", r.RequestURI)
		}
		checkInternalHeaders(t, r.Header, "test-mem")
		w.Header().Set("X-Test", "pass")
		w.WriteHeader(422)
		io.WriteString(w, "原始业务响应")
	}))
	defer upstream.Close()
	client := &resolver{upstream: upstream.URL}
	missing := common.ForwardAuth(ProxyHandler(client, map[string]string{"agent": "test-agent"}, time.Second))
	checkError(t, missing, request("POST", "/mem/v1/42", "user", ""), 500, 200010)
	h := common.ForwardAuth(ProxyHandler(client, map[string]string{"mem": "test-mem", "agent": "test-agent"}, time.Second))
	req := request("POST", "/mem/v1/42?a=1&a=2", "user", "data")
	req.Header.Set("X-Icarus-Identity-Type", "agent")
	req.Header.Set("X-I-Type", "agent")
	req.Header.Add("X-I-Key", "caller-supplied")
	req.Header.Add("X-I-Key", "duplicate")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 422 || rec.Header().Get("X-Test") != "pass" || rec.Body.String() != "原始业务响应" {
		t.Fatal(rec)
	}
	for _, tc := range []struct {
		path, kind   string
		upgrade      bool
		status, code int
	}{
		{"/other/v1/42", "user", false, 404, 200001}, {"/mem/unknown", "user", false, 404, 200002}, {"/mem/v1/42%2F19", "user", false, 404, 200002}, {"/mem/v1/42", "", false, 401, 200004}, {"/mem/v1/42", "agent", false, 403, 200005}, {"/mem/v1/42", "user", true, 400, 200006}, {"/mem/v1/42", "down", false, 503, 200007},
	} {
		req := request("POST", tc.path, tc.kind, "")
		if tc.upgrade {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
		}
		checkError(t, h, req, tc.status, tc.code)
	}
	client.disabled = true
	checkError(t, h, request("POST", "/mem/v1/42", "user", ""), 403, 200003)
}
func checkError(t *testing.T, h http.Handler, r *http.Request, want, code int) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	var body struct {
		Code    int
		Message string
		Data    any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != want || body.Code != code || body.Message == "" || body.Data != nil {
		t.Fatalf("%s 预期 %d/%d，实际 %d %s", r.URL, want, code, rec.Code, rec.Body.String())
	}
}
func TestStreams(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: hello\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) {
		var msg string
		if websocket.Message.Receive(ws, &msg) == nil {
			websocket.Message.Send(ws, msg)
		}
	}))
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkInternalHeaders(t, r.Header, "test-stream")
		mux.ServeHTTP(w, r)
	}))
	defer up.Close()
	keys := map[string]string{"mem": "test-stream"}
	server := httptest.NewServer(common.ForwardAuth(ProxyHandler(&resolver{upstream: up.URL}, keys, time.Second)))
	defer server.Close()
	req, _ := http.NewRequest("GET", server.URL+"/mem/events", nil)
	req.Header = request("GET", "/", "user", "").Header
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	resp.Body.Close()
	if err != nil || line != "data: hello\n" {
		t.Fatalf("首事件未及时到达：%q %v", line, err)
	}
	cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(server.URL, "http")+"/mem/ws", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Header = req.Header
	ws, err := cfg.DialContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetDeadline(time.Now().Add(3 * time.Second))
	if err := websocket.Message.Send(ws, "ping"); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := websocket.Message.Receive(ws, &got); err != nil || got != "ping" {
		t.Fatalf("双向转发失败：%q %v", got, err)
	}
}
