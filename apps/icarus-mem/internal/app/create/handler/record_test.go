package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

func recordRouter(svc *service.RecordCreateService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(response.RecoveryMiddleware(), response.ErrorMiddleware())
	NewRecordCreateHandler(svc).RegisterRoutes(router.Group("/api/app"))
	return router
}

func TestRecordCreateHandlerErrors(t *testing.T) {
	chID := "019b6fc0-0000-7000-8000-000000000001"
	valid := fmt.Sprintf(`{"channel_id":%q,"source_ref":"conv-1","events":[{"ref":"e1","content":"ok","importance":0.6,"source_trust":1,"source":"s"}]}`, chID)

	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	db.Statement.ConnPool = &knowledgeHandlerPool{ConnPool: db.Statement.ConnPool}
	readySvc := service.NewRecordCreateService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(nil)),
		channel.NewChannelService(channel.NewChannelRepository(nil)),
		event.NewEventService(event.NewEventRepository(nil)),
		rule.NewRuleService(rule.NewRuleRepository(nil)),
		entity.NewEntityService(entity.NewEntityRepository(nil)),
		link.NewLinkService(link.NewLinkRepository(nil)),
		new(testGraphWriter), 5000000000, testEmbedder{})
	unavailableSvc := service.NewRecordCreateService(nil, nil, nil, nil, nil, nil, nil, new(testGraphWriter), 5000000000, testEmbedder{})
	for _, tc := range []struct {
		name        string
		svc         *service.RecordCreateService
		body        string
		wantCode    int
		wantStage   string
		wantPath    string
		wantObjType string
	}{
		{"unavailable db", unavailableSvc, valid, 900002, "begin", "", "record"},
		{"empty body", unavailableSvc, "", 100002, "decode", "", "record"},
		{"invalid json", unavailableSvc, "{", 100003, "decode", "", "record"},
		{"trailing json", unavailableSvc, valid + "{}", 100003, "decode", "", "record"},
		{"nested decay_days", unavailableSvc, fmt.Sprintf(`{"channel_id":%q,"source_ref":"c","events":[{"ref":"e1","content":"x","importance":0.6,"source_trust":1,"source":"s","decay_days":7}]}`, chID), 100003, "decode", "events[0].decay_days", "event"},
		{"explicit null group", readySvc, fmt.Sprintf(`{"channel_id":%q,"source_ref":"c","events":null}`, chID), 100001, "validate", "events", "record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := httptest.NewRecorder()
			recordRouter(tc.svc).ServeHTTP(writer, httptest.NewRequest(http.MethodPost, "/api/app/records", strings.NewReader(tc.body)))
			var result struct {
				Code  int              `json:"code"`
				Data  any              `json:"data"`
				Error *dto.CreateError `json:"error"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != tc.wantCode || result.Data != nil || result.Error == nil {
				t.Fatalf("HTTP %d %s, err=%v", writer.Code, writer.Body, err)
			}
			if result.Error.Stage != tc.wantStage || len(result.Error.Issues) == 0 || result.Error.Issues[0].ObjectType != tc.wantObjType || result.Error.Issues[0].Path != tc.wantPath {
				t.Fatalf("error = %+v", result.Error)
			}
		})
	}
}

func TestRecordCreateHandlerSuccess(t *testing.T) {
	chID := uuid.MustParse("019b6fc0-0000-7000-8000-000000000001")
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	db.Statement.ConnPool = &knowledgeHandlerPool{ConnPool: db.Statement.ConnPool}
	_ = db.Callback().Query().After("gorm:query").Register("test:rec_handler_ch", func(db *gorm.DB) {
		if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
			*dest = []channel.Channel{{ID: chID, Status: "active"}}
		}
	})
	svc := service.NewRecordCreateService(
		db,
		memory.NewMemoryService(memory.NewMemoryRepository(nil)),
		channel.NewChannelService(channel.NewChannelRepository(nil)),
		event.NewEventService(event.NewEventRepository(nil)),
		rule.NewRuleService(rule.NewRuleRepository(nil)),
		entity.NewEntityService(entity.NewEntityRepository(nil)),
		link.NewLinkService(link.NewLinkRepository(nil)),
		new(testGraphWriter), 5000000000, testEmbedder{})

	body := fmt.Sprintf(`{
		"channel_id":%q,
		"source_ref":"conv-1",
		"events":[{"ref":"e1","content":"上线成功","importance":0.6,"source_trust":1,"source":"task"}],
		"rules":[{"ref":"r1","content":"记录日志","importance":0.8,"source_trust":1,"source":"user"}],
		"links":[{"from":{"ref":"r1"},"to":{"ref":"e1"},"category":"related","description":"关联","source":"user"}]
	}`, chID)
	writer := httptest.NewRecorder()
	recordRouter(svc).ServeHTTP(writer, httptest.NewRequest(http.MethodPost, "/api/app/records", strings.NewReader(body)))
	var result struct {
		Code int                       `json:"code"`
		Data *dto.RecordCreateResponse `json:"data"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 0 || result.Data == nil {
		t.Fatalf("HTTP %d %s, err=%v", writer.Code, writer.Body, err)
	}
	if len(result.Data.Events) != 1 || len(result.Data.Rules) != 1 || result.Data.Entities == nil || len(result.Data.Links) != 1 || len(result.Data.Memberships) != 2 {
		t.Fatalf("data = %+v", result.Data)
	}
}
