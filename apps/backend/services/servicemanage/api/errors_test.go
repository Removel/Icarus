package main

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestServiceHTTPErrors(t *testing.T) {
	client := &serviceClient{}
	h := serviceRoutes(t, client)
	requestService(t, h, "GET", "/services", "", 100006)
	requestService(t, h, "GET", "/services", "", 100006, "Bearer uk_one", "Bearer uk_two")
	requestService(t, h, "POST", "/services", `{`, 100003, "Bearer uk_source")
	requestService(t, h, "POST", "/services", `null`, 100003, "Bearer uk_source")
	requestService(t, h, "POST", "/services/status", `{"capabilities":null}`, 100002, "Bearer sk_source")
	requestService(t, h, "PATCH", "/services/"+testID, `{}`, 100002, "Bearer uk_source")
	requestService(t, h, "POST", "/services/offline", `{"service_id":"other"}`, 100003, "Bearer sk_source")
	requestService(t, h, "POST", "/services/status", `{"service_id":"other"}`, 100003, "Bearer sk_source")
	requestService(t, h, "POST", "/services/"+testID+"/keys/reset", `{"key_type":"bad"}`, 100001, "Bearer uk_source")
	requestService(t, h, "PATCH", "/services/"+testID, `{"service_id":"other","enabled":true}`, 100003, "Bearer uk_source")
	if client.calls != 0 {
		t.Fatal("无效请求不应进入 RPC")
	}
	for grpcCode, code := range map[codes.Code]int{codes.Unauthenticated: 100006, codes.PermissionDenied: 100007, codes.NotFound: 300001, codes.AlreadyExists: 300002, codes.Unavailable: 900002, codes.DeadlineExceeded: 900003} {
		client.err = status.Error(grpcCode, "private")
		requestService(t, h, "GET", "/services", "", code, "Bearer uk_source")
	}
}
