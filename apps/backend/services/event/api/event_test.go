package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEventHealth(t *testing.T) {
	w := httptest.NewRecorder()
	routes(t).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("健康检查返回 HTTP %d", w.Code)
	}
}
