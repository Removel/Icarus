package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/proxy/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/proxy/internal/svc"
)

func TestHealth(t *testing.T) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	HealthHandler(svc.NewServiceContext(config.Config{}))(w, req)
	if w.Code != http.StatusOK || w.Body.String() != `{"status":"ok"}` {
		t.Fatalf("探活失败: %d %s", w.Code, w.Body)
	}
}
