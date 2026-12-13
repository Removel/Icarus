package forward

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
)

func Compatible(r *http.Request, protocol string) bool {
	upgrade := httpguts.HeaderValuesContainsToken(r.Header.Values("Connection"), "upgrade")
	if protocol == "websocket" {
		return upgrade && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && r.Method == http.MethodGet && r.Header.Get("Sec-WebSocket-Key") != "" && r.Header.Get("Sec-WebSocket-Version") == "13"
	}
	return !upgrade && len(r.Header.Values("Upgrade")) == 0
}

func Serve(w http.ResponseWriter, r *http.Request, target *url.URL, path, protocol, identity, key string, timeout time.Duration, fail func(http.ResponseWriter, int)) {
	if protocol == "http" {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		r = r.WithContext(ctx)
	}
	proxy := httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = target.Scheme
			p.Out.URL.Host = target.Host
			p.Out.Host = target.Host
			p.Out.URL.Path = path
			p.Out.URL.RawPath = ""
			p.Out.Header.Del("Authorization")
			p.Out.Header.Del("X-Device-ID")
			p.Out.Header.Del("X-Icarus-Identity-Type")
			p.Out.Header.Set("X-I-Key", key)
			p.Out.Header.Set("X-I-Type", identity)
			if protocol == "sse" {
				p.Out.Header.Set("Accept", "text/event-stream")
				p.Out.Header.Set("Accept-Encoding", "identity")
			}
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			var netErr net.Error
			if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
				fail(w, 200009)
				return
			}
			fail(w, 200008)
		},
	}
	proxy.ServeHTTP(w, r)
}
