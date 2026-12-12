package common

import (
	"net/http"

	"google.golang.org/grpc/metadata"
)

// ForwardAuth 只转发认证凭据，保留重复请求头供 RPC 拦截器校验。
func ForwardAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var pairs []string
		for _, name := range []string{"authorization", "x-device-id"} {
			for _, value := range r.Header.Values(name) {
				pairs = append(pairs, name, value)
			}
		}
		if len(pairs) > 0 {
			r = r.WithContext(metadata.AppendToOutgoingContext(r.Context(), pairs...))
		}
		next(w, r)
	}
}
