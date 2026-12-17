package handler

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func Proxy(client pb.ServiceManageClient) http.HandlerFunc {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	transport.ResponseHeaderTimeout = 30 * time.Second
	return func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/proxy/")
		name, suffix, _ := strings.Cut(rest, "/")
		if !ok || name == "" {
			http.NotFound(w, r)
			return
		}
		rawPath := "/" + suffix
		path, err := url.PathUnescape(rawPath)
		if err != nil || strings.Contains(path, `\`) || strings.Contains(path+"/", "/../") || strings.Contains(path+"/", "/./") {
			proxyError(w, http.StatusBadRequest)
			return
		}
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || auth[0] == "" {
			proxyError(w, http.StatusUnauthorized)
			return
		}
		// 仅将来源凭据和目标名称发给内部 RPC，保留请求体供上游流式读取。
		ctx := metadata.NewOutgoingContext(r.Context(), metadata.Pairs("authorization", auth[0]))
		resolved, err := client.ResolveProxy(ctx, &pb.ResolveProxyRequest{ServiceName: name})
		if err != nil {
			proxyError(w, resolveStatus(err))
			return
		}
		target, err := url.Parse(resolved.GetUrl())
		if err != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") || resolved.GetUserKey() == "" {
			proxyError(w, http.StatusBadGateway)
			return
		}
		proxy := httputil.ReverseProxy{
			Transport: transport,
			Rewrite: func(p *httputil.ProxyRequest) {
				p.Out.URL.Path, p.Out.URL.RawPath = path, rawPath
				p.SetURL(target)
				p.Out.Host = target.Host
				for _, header := range []string{"X-I-Key", "X-I-Type", "X-Device-ID", "X-Icarus-Identity-Type", "X-Service-Key"} {
					p.Out.Header.Del(header)
				}
				p.Out.Header.Set("Authorization", "Bearer "+resolved.UserKey)
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				var netErr net.Error
				if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
					proxyError(w, http.StatusGatewayTimeout)
					return
				}
				proxyError(w, http.StatusBadGateway)
			},
		}
		proxy.ServeHTTP(w, r)
	}
}

func resolveStatus(err error) int {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest
	case codes.Unauthenticated:
		return http.StatusUnauthorized
	case codes.PermissionDenied:
		return http.StatusForbidden
	case codes.NotFound:
		return http.StatusNotFound
	case codes.Unavailable, codes.FailedPrecondition:
		return http.StatusServiceUnavailable
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}

func proxyError(w http.ResponseWriter, code int) {
	httpx.WriteJson(w, code, map[string]any{"code": code, "message": http.StatusText(code), "data": nil})
}
