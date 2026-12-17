package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestLifecycleHandlersUsageAndMaintain(t *testing.T) {
	id := uuid.MustParse("019b6fc0-0000-7000-8000-000000000011")
	d14 := float32(14)
	tOld := time.Now().UTC().Add(-100 * 24 * time.Hour)

	db := newHandlerTestDB(t)
	_ = db.Callback().Query().After("gorm:query").Register("test:lfq", func(d *gorm.DB) {
		if dest, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*dest = []memory.Memory{
				{ID: id, Kind: "event", Status: "active", Tier: "short", Importance: 0.5, SourceTrust: 0.8, UseCount: 2, DecayDays: &d14, LastUsedAt: &tOld},
			}
		}
	})
	_ = db.Callback().Update().After("gorm:update").Register("test:lfu", func(d *gorm.DB) { d.RowsAffected = 1 })

	router := newHandlerTestRouter(t, db, nil)

	wUsage := httptest.NewRecorder()
	router.ServeHTTP(wUsage, httptest.NewRequest("POST", "/api/app/memories/usage", strings.NewReader(`{"memory_ids":["`+id.String()+`"]}`)))
	var resUsage struct {
		Code int `json:"code"`
		Data struct {
			Items []struct {
				UseCount int32  `json:"use_count"`
				Tier     string `json:"tier"`
				Promoted bool   `json:"promoted"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wUsage.Body.Bytes(), &resUsage); err != nil || wUsage.Code != 200 || resUsage.Code != 0 ||
		len(resUsage.Data.Items) != 1 || resUsage.Data.Items[0].UseCount != 3 || resUsage.Data.Items[0].Tier != "mid" || !resUsage.Data.Items[0].Promoted {
		t.Fatalf("usage 请求失败: HTTP %d %s, err=%v", wUsage.Code, wUsage.Body, err)
	}

	wMaint := httptest.NewRecorder()
	router.ServeHTTP(wMaint, httptest.NewRequest("POST", "/api/app/memories/maintain", strings.NewReader(`{"dry_run":true,"limit":50}`)))
	var resMaint struct {
		Code int `json:"code"`
		Data struct {
			DryRun    bool  `json:"dry_run"`
			Evaluated int   `json:"evaluated"`
			Archived  []any `json:"archived"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wMaint.Body.Bytes(), &resMaint); err != nil || wMaint.Code != 200 || resMaint.Code != 0 ||
		!resMaint.Data.DryRun || resMaint.Data.Evaluated != 1 || len(resMaint.Data.Archived) != 1 {
		t.Fatalf("maintain 请求失败: HTTP %d %s, err=%v", wMaint.Code, wMaint.Body, err)
	}
}
