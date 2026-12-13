package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/forward"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxy"
	"github.com/zeromicro/go-zero/core/breaker"
	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// 只把路由和凭据交给 RPC，原始请求体留给上游读取。
func ProxyHandler(client proxy.Proxy, keys map[string]string, timeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		target, suffix, hasPath := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if !hasPath || target == "proxy" || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
			fail(w, 200002)
			return
		}
		path := "/" + suffix
		res, err := client.Resolve(r.Context(), &proxy.ResolveRequest{
			Target: target, Method: r.Method, Path: path, Websocket: forward.Compatible(r, "websocket"),
		})
		if err != nil {
			code, body := ErrorResponse(err)
			httpx.WriteJsonCtx(r.Context(), w, code, body)
			return
		}
		if res.Code != 0 {
			fail(w, int(res.Code))
			return
		}
		if !forward.Compatible(r, res.Protocol) {
			fail(w, 200006)
			return
		}
		key := keys[target]
		upstream, err := url.Parse(res.Upstream)
		if err != nil || upstream.Host == "" || res.IdentityType == "" || key == "" {
			fail(w, 200010)
			return
		}
		forward.Serve(w, r, upstream, path, res.Protocol, res.IdentityType, key, timeout, fail)
	}
}

var failures = map[int]struct {
	status  int
	message string
}{
	200001: {404, "目标子系统不存在"},
	200002: {404, "接口未注册"},
	200003: {403, "接口已禁用"},
	200004: {401, "身份认证失败"},
	200005: {403, "权限不足"},
	200006: {400, "请求协议不匹配"},
	200007: {503, "认证服务不可用"},
	200008: {502, "目标服务不可用"},
	200009: {504, "目标服务响应超时"},
	200010: {500, "代理服务内部错误"},
	200011: {400, "规则无效或路由冲突"},
	200012: {409, "能力已注册"},
}

func failure(code int) (int, any) {
	if _, ok := failures[code]; !ok {
		code = 200010
	}
	e := failures[code]
	return e.status, map[string]any{"code": code, "message": e.message, "data": nil}
}

func fail(w http.ResponseWriter, code int) {
	s, body := failure(code)
	httpx.WriteJson(w, s, body)
}

func ErrorResponse(err error) (int, any) {
	switch status.Code(err) {
	case codes.NotFound:
		return failure(200002)
	case codes.Unauthenticated:
		return failure(200004)
	case codes.PermissionDenied:
		return failure(200005)
	case codes.DeadlineExceeded, codes.Unavailable:
		return failure(200007)
	case codes.AlreadyExists:
		return failure(200012)
	case codes.InvalidArgument:
		return failure(200011)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, breaker.ErrServiceUnavailable) {
		return failure(200007)
	}
	if _, ok := status.FromError(err); ok {
		return failure(200010)
	}
	return failure(200011)
}
