package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"google.golang.org/grpc/metadata"
)

func serviceRoutes(t *testing.T, client pb.ServiceManageClient) http.Handler {
	t.Helper()
	var c config
	if err := conf.Load("etc/servicemanage-api.yaml", &c); err != nil {
		t.Fatal(err)
	}
	server := newServer(c.RestConf, client)
	t.Cleanup(server.Stop)
	h, err := rest.NewServerless(server)
	if err != nil {
		t.Fatal(err)
	}
	return http.HandlerFunc(h.Serve)
}

func requestService(t *testing.T, h http.Handler, method, path, body string, code int, auth ...string) string {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for _, value := range auth {
		r.Header.Add("Authorization", value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var response struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Code != code || response.Message == "" || len(response.Data) == 0 {
		t.Fatalf("%s %s：期望业务码 %d，实际 HTTP %d %s", method, path, code, w.Code, w.Body.String())
	}
	if code != 0 && (string(response.Data) != "null" || strings.Contains(response.Message, "private")) {
		t.Fatal("错误响应泄露内部信息")
	}
	return string(response.Data)
}

const testID = "64cf4267-6527-4f56-9d10-7c4e61c47783"

type serviceClient struct {
	pb.ServiceManageClient
	calls   int
	request any
	auth    []string
	err     error
}

func (c *serviceClient) record(ctx context.Context, in any) error {
	c.calls++
	c.request = in
	md, _ := metadata.FromOutgoingContext(ctx)
	c.auth = md.Get("authorization")
	return c.err
}
