package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"golang.org/x/net/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type testResolver struct {
	pb.ServiceManageClient
	baseURL string
}

func (r testResolver) ResolveProxy(ctx context.Context, in *pb.ResolveProxyRequest, _ ...grpc.CallOption) (*pb.ResolveProxyResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if auth := md.Get("authorization"); len(auth) != 1 || auth[0] != "Bearer uk_source" {
		return nil, status.Error(codes.Unauthenticated, "无效凭据")
	}
	switch in.ServiceName {
	case "agent", "mem":
		return &pb.ResolveProxyResponse{Url: r.baseURL + "/" + in.ServiceName + "/", UserKey: "uk_" + in.ServiceName}, nil
	case "offline":
		return nil, status.Error(codes.FailedPrecondition, "离线")
	case "disabled":
		return nil, status.Error(codes.PermissionDenied, "已禁用")
	default:
		return nil, status.Error(codes.NotFound, "未注册")
	}
}

func apiHandler(t *testing.T, baseURL string) http.Handler {
	return serviceRoutes(t, testResolver{baseURL: baseURL})
}

func TestDynamicProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.Split(r.URL.Path, "/")[1]
		if r.Method != "PATCH" || r.URL.EscapedPath() != "/"+name+"/api/a%2Fb" || r.URL.RawQuery != "x=a%2Bb&x=2" || r.Host == "backend:18090" {
			t.Errorf("目标路径、Host 或参数不符：%s %s %s", r.Method, r.Host, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer uk_"+name || r.Header.Get("X-I-Key") != "" || r.Header.Get("X-I-Type") != "" || r.Header.Get("X-Trace") != "trace" {
			t.Error("凭据替换或请求头透传错误")
		}
		if data, err := io.ReadAll(r.Body); err != nil || string(data) != "raw-body" {
			t.Error("未透传原始请求体")
		}
		w.Header().Set("X-Result", name)
		w.WriteHeader(http.StatusUnprocessableEntity)
		io.WriteString(w, "upstream-body")
	}))
	defer upstream.Close()
	handler := apiHandler(t, upstream.URL)
	for _, name := range []string{"agent", "mem"} {
		req := httptest.NewRequest("PATCH", "http://backend:18090/proxy/"+name+"/api/a%2Fb?x=a%2Bb&x=2", strings.NewReader("raw-body"))
		req.Header.Set("Authorization", "Bearer uk_source")
		req.Header.Set("X-I-Key", "discard")
		req.Header.Set("X-I-Type", "discard")
		req.Header.Set("X-Trace", "trace")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != 422 || w.Header().Get("X-Result") != name || w.Body.String() != "upstream-body" {
			t.Fatalf("%s 响应透传失败：%d %s", name, w.Code, w.Body.String())
		}
	}
}

func TestProxyStreams(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/agent/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: ok\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.Handle("/agent/ws", websocket.Handler(func(ws *websocket.Conn) {
		var msg string
		if websocket.Message.Receive(ws, &msg) == nil {
			websocket.Message.Send(ws, msg)
		}
	}))
	upstream := httptest.NewServer(mux)
	defer upstream.Close()
	proxy := httptest.NewServer(apiHandler(t, upstream.URL))
	defer proxy.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, proxy.URL+"/proxy/agent/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer uk_source")
	resp, err := proxy.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("data: ok\n\n"))
	_, err = io.ReadFull(resp.Body, buf)
	resp.Body.Close()
	if err != nil || string(buf) != "data: ok\n\n" {
		t.Fatalf("SSE 首条消息未及时送达：%v", err)
	}
	cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(proxy.URL, "http")+"/proxy/agent/ws", proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Header = req.Header.Clone()
	ws, err := cfg.DialContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetDeadline(time.Now().Add(3 * time.Second))
	if err := websocket.Message.Send(ws, "ping"); err != nil {
		t.Fatal(err)
	}
	var reply string
	if err := websocket.Message.Receive(ws, &reply); err != nil || reply != "ping" {
		t.Fatalf("WebSocket 双向转发失败：%v", err)
	}
}

func TestProxyRejected(t *testing.T) {
	handler := apiHandler(t, "")
	for _, tc := range []struct {
		path, auth string
		code       int
	}{
		{"/agent/api/x", "Bearer uk_source", 404},
		{"/proxy/agent/api/x", "", 401},
		{"/proxy/agent/api/x", "Bearer uk_bad", 401},
		{"/proxy/missing/api/x", "Bearer uk_source", 404},
		{"/proxy/disabled/api/x", "Bearer uk_source", 403},
		{"/proxy/offline/api/x", "Bearer uk_source", 503},
		{"/proxy/agent/%2e%2e/config", "Bearer uk_source", 400},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Errorf("%s 期望 %d，实际 %d", tc.path, tc.code, w.Code)
		}
	}
}
