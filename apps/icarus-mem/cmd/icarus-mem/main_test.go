package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

func TestKnowledgeRouteUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("metadata", `{"title":"知识","description":"摘要","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`); err != nil {
		t.Fatal(err)
	}
	file, err := form.CreateFormFile("file", "a.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		connection *gorm.DB
	}{
		{"no database", nil},
		{"database without document store", db},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.Use(gin.Logger(), response.RecoveryMiddleware(), response.ErrorMiddleware())
			registerRoutes(router, tc.connection, nil, nil, 5000000000, testEmbedder{})
			request := httptest.NewRequest("POST", "/api/app/knowledge", bytes.NewReader(body.Bytes()))
			request.Header.Set("Content-Type", form.FormDataContentType())
			writer := httptest.NewRecorder()
			router.ServeHTTP(writer, request)
			var result struct {
				Code  int `json:"code"`
				Error struct {
					Stage string `json:"stage"`
				} `json:"error"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 900002 || result.Error.Stage != "begin" {
				t.Fatalf("缺少依赖应优雅返回不可用: HTTP %d %s, %v", writer.Code, writer.Body, err)
			}
		})
	}
}

func TestRecordsRoutesUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		connection *gorm.DB
		path       string
		body       string
	}{
		{"records no db", nil, "/api/app/records", `{"channel_id":"01900000-0000-7000-8000-000000000001","source_ref":"c","events":[{"ref":"e1","content":"事件","importance":0.6,"source_trust":1,"source":"s"}]}`},
		{"records knowledge no db", nil, "/api/app/records/knowledge", ""},
		{"records knowledge db without docstore", db, "/api/app/records/knowledge", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.Use(gin.Logger(), response.RecoveryMiddleware(), response.ErrorMiddleware())
			registerRoutes(router, tc.connection, nil, nil, 5000000000, testEmbedder{})
			writer := httptest.NewRecorder()
			router.ServeHTTP(writer, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
			var result struct {
				Code  int `json:"code"`
				Error struct {
					Stage string `json:"stage"`
				} `json:"error"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 900002 || result.Error.Stage != "begin" {
				t.Fatalf("缺少依赖应优雅返回不可用: HTTP %d %s, %v", writer.Code, writer.Body, err)
			}
		})
	}
}

func TestRecoveryAndErrorMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Logger(), response.RecoveryMiddleware(), response.ErrorMiddleware())
	registerRoutes(router, nil, nil, nil, 5000000000, testEmbedder{})
	router.GET("/panic", func(*gin.Context) { panic("private panic detail") })
	writer := httptest.NewRecorder()
	router.ServeHTTP(writer, httptest.NewRequest("GET", "/panic", nil))
	var result struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 900001 || strings.Contains(writer.Body.String(), "private panic detail") {
		t.Fatalf("panic 必须返回安全业务响应: HTTP %d %s, %v", writer.Code, writer.Body, err)
	}
}

func TestRouteGroups(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Logger(), response.RecoveryMiddleware(), response.ErrorMiddleware())
	registerRoutes(router, nil, nil, nil, 5000000000, testEmbedder{})
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/domain/memories", "", 200},
		{"GET", "/api/domain/events", "", 200},
		{"POST", "/api/app/events", `{"content":"事件","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`, 200},
		{"POST", "/api/app/events/batch", `{"items":[]}`, 200},
		{"GET", "/api/domain/rules", "", 200},
		{"POST", "/api/app/rules", `{"content":"先给结论","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`, 200},
		{"POST", "/api/app/rules/batch", `{"items":[]}`, 200},
		{"GET", "/api/domain/entities", "", 200},
		{"POST", "/api/app/entities", `{"node_type":"entity","entity_type":"person","name":"张三","tier":"long","importance":0,"source_trust":1,"source":"conversation","decay_days":null}`, 200},
		{"POST", "/api/app/entities/batch", `{"items":[]}`, 200},
		{"GET", "/api/domain/channels", "", 200},
		{"POST", "/api/app/channels", `{"name":"工作","description":"工作记忆"}`, 200},
		{"POST", "/api/app/channels/batch", `{"items":[]}`, 200},
		{"GET", "/api/domain/links", "", 200},
		{"POST", "/api/app/links", `{"from_kind":"memory","from_ref":"01900000-0000-7000-8000-000000000001","to_kind":"channel","to_ref":"01900000-0000-7000-8000-000000000002","category":"membership","description":"归属","source":"conversation"}`, 200},
		{"POST", "/api/app/links/batch", `{"items":[]}`, 200},
		{"POST", "/api/app/records", `{"channel_id":"01900000-0000-7000-8000-000000000001","source_ref":"c","events":[{"ref":"e1","content":"事件","importance":0.6,"source_trust":1,"source":"s"}]}`, 200},
		{"POST", "/api/app/records/knowledge", ``, 200},
		{"DELETE", "/api/app/memories/01900000-0000-7000-8000-000000000001", "", 200},
		{"DELETE", "/api/app/memories/batch", `{"ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"DELETE", "/api/app/memories/01900000-0000-7000-8000-000000000001/hard", "", 200},
		{"DELETE", "/api/app/memories/batch/hard", `{"ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"DELETE", "/api/app/channels/01900000-0000-7000-8000-000000000001", "", 200},
		{"DELETE", "/api/app/channels/batch", `{"ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"DELETE", "/api/app/channels/01900000-0000-7000-8000-000000000001/hard", "", 200},
		{"DELETE", "/api/app/channels/batch/hard", `{"ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"DELETE", "/api/app/links/01900000-0000-7000-8000-000000000001", "", 200},
		{"DELETE", "/api/app/links/batch", `{"ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"DELETE", "/api/app/links/01900000-0000-7000-8000-000000000001/hard", "", 200},
		{"DELETE", "/api/app/links/batch/hard", `{"ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"PATCH", "/api/app/events/01900000-0000-7000-8000-000000000001", `{"content":"x"}`, 200},
		{"PATCH", "/api/app/events/batch", `{"items":[{"id":"01900000-0000-7000-8000-000000000001","content":"x"}]}`, 200},
		{"PATCH", "/api/app/rules/01900000-0000-7000-8000-000000000001", `{"content":"x"}`, 200},
		{"PATCH", "/api/app/rules/batch", `{"items":[{"id":"01900000-0000-7000-8000-000000000001","content":"x"}]}`, 200},
		{"PATCH", "/api/app/entities/01900000-0000-7000-8000-000000000001", `{"name":"x"}`, 200},
		{"PATCH", "/api/app/entities/batch", `{"items":[{"id":"01900000-0000-7000-8000-000000000001","name":"x"}]}`, 200},
		{"PATCH", "/api/app/knowledge/01900000-0000-7000-8000-000000000001", `{"title":"x"}`, 200},
		{"PATCH", "/api/app/knowledge/batch", `{"items":[{"id":"01900000-0000-7000-8000-000000000001","title":"x"}]}`, 200},
		{"PATCH", "/api/app/channels/01900000-0000-7000-8000-000000000001", `{"name":"x"}`, 200},
		{"PATCH", "/api/app/channels/batch", `{"items":[{"id":"01900000-0000-7000-8000-000000000001","name":"x"}]}`, 200},
		{"PATCH", "/api/app/links/01900000-0000-7000-8000-000000000001", `{"description":"x"}`, 200},
		{"PATCH", "/api/app/links/batch", `{"items":[{"id":"01900000-0000-7000-8000-000000000001","description":"x"}]}`, 200},
		{"POST", "/api/app/memories/usage", `{"memory_ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"POST", "/api/app/memories/maintain", `{}`, 200},
		{"POST", "/api/app/memories/batch-get", `{"ids":["01900000-0000-7000-8000-000000000001"]}`, 200},
		{"GET", "/api/app/knowledge/01900000-0000-7000-8000-000000000001/content", "", 200},
		{"POST", "/api/app/memories/recall/shallow", `{"channel_id":"01900000-0000-7000-8000-000000000001","mode":"bootstrap"}`, 200},
		{"POST", "/api/app/memories/search", `{"query":"x"}`, 200},
		{"POST", "/api/app/memories/search/evolution", `{"memory_id":"01900000-0000-7000-8000-000000000001"}`, 200},
		{"POST", "/api/app/memories/search/links", `{"anchor_id":"01900000-0000-7000-8000-000000000001"}`, 200},
		{"GET", "/entities", "", 404},
		{"GET", "/rules", "", 404},
		{"GET", "/events", "", 404},
		{"GET", "/memories", "", 404},
		{"GET", "/api/app/events", "", 404},
		{"GET", "/api/app/knowledge", "", 404},
		{"POST", "/api/app/knowledge/batch", "", 404},
		{"POST", "/knowledge", "", 404},
	} {
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if writer.Code != tc.status {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, writer.Code, writer.Body)
		}
	}
}

func TestDeleteRoutesUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Logger(), response.RecoveryMiddleware(), response.ErrorMiddleware())
	registerRoutes(router, nil, nil, nil, 5000000000, testEmbedder{})
	for _, tc := range []struct {
		name, path, body string
	}{
		{"memories single", "/api/app/memories/01900000-0000-7000-8000-000000000001", ""},
		{"channels batch", "/api/app/channels/batch", `{"ids":["01900000-0000-7000-8000-000000000001"]}`},
		{"links hard", "/api/app/links/01900000-0000-7000-8000-000000000001/hard", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := httptest.NewRecorder()
			router.ServeHTTP(writer, httptest.NewRequest("DELETE", tc.path, strings.NewReader(tc.body)))
			var result struct {
				Code  int `json:"code"`
				Error struct {
					Stage string `json:"stage"`
				} `json:"error"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 900002 || result.Error.Stage != "begin" {
				t.Fatalf("缺少依赖应返回 900002 + begin: HTTP %d %s, %v", writer.Code, writer.Body, err)
			}
		})
	}
}

func TestUpdateRoutesUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Logger(), response.RecoveryMiddleware(), response.ErrorMiddleware())
	registerRoutes(router, nil, nil, nil, 5000000000, testEmbedder{})
	for _, tc := range []struct {
		name, method, path, body string
	}{
		{"events single", "PATCH", "/api/app/events/01900000-0000-7000-8000-000000000001", `{"content":"x"}`},
		{"knowledge single", "PATCH", "/api/app/knowledge/01900000-0000-7000-8000-000000000001", `{"title":"x"}`},
		{"channels batch", "PATCH", "/api/app/channels/batch", `{"items":[{"id":"01900000-0000-7000-8000-000000000001","name":"x"}]}`},
		{"links single", "PATCH", "/api/app/links/01900000-0000-7000-8000-000000000001", `{"description":"x"}`},
		{"memories usage", "POST", "/api/app/memories/usage", `{"memory_ids":["01900000-0000-7000-8000-000000000001"]}`},
		{"memories maintain", "POST", "/api/app/memories/maintain", `{}`},
		{"read batch-get", "POST", "/api/app/memories/batch-get", `{"ids":["01900000-0000-7000-8000-000000000001"]}`},
		{"read knowledge content", "GET", "/api/app/knowledge/01900000-0000-7000-8000-000000000001/content", ""},
		{"read shallow recall", "POST", "/api/app/memories/recall/shallow", `{"channel_id":"01900000-0000-7000-8000-000000000001","mode":"bootstrap"}`},
		{"read search", "POST", "/api/app/memories/search", `{"query":"x"}`},
		{"read evolution", "POST", "/api/app/memories/search/evolution", `{"memory_id":"01900000-0000-7000-8000-000000000001"}`},
		{"read links", "POST", "/api/app/memories/search/links", `{"anchor_id":"01900000-0000-7000-8000-000000000001"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := httptest.NewRecorder()
			router.ServeHTTP(writer, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			var result struct {
				Code  int `json:"code"`
				Error struct {
					Stage string `json:"stage"`
				} `json:"error"`
			}
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 900002 || result.Error.Stage != "begin" {
				t.Fatalf("缺少依赖应返回 900002 + begin: HTTP %d %s, %v", writer.Code, writer.Body, err)
			}
		})
	}
}

type mainGraphWriter struct {
	calls int
	props map[string]any
}

func (g *mainGraphWriter) Exec(_ context.Context, _ string, p map[string]any) (*falkordb.QueryResult, error) {
	g.calls++
	g.props = p["props"].(map[string]any)
	return falkordb.QueryResultNew(&falkordb.Graph{}, []any{
		[]any{[]any{int64(falkordb.COLUMN_SCALAR), "props"}},
		[]any{[]any{[]any{
			int64(falkordb.VALUE_MAP),
			[]any{"id", []any{int64(falkordb.VALUE_STRING), "id"}},
		}}},
		[]any{"Nodes deleted: 1", "Relationships deleted: 1"},
	})
}

func (g *mainGraphWriter) Read(_ context.Context, q string, p map[string]any) (*falkordb.QueryResult, error) {
	g.calls++
	rows := []any{}
	if strings.Contains(q, "RETURN s.id AS id") {
		rows = append(rows, []any{[]any{int64(falkordb.VALUE_STRING), p["id"].(uuid.UUID).String()}})
	}
	return falkordb.QueryResultNew(&falkordb.Graph{}, []any{[]any{[]any{int64(falkordb.COLUMN_SCALAR), "id"}}, rows, []any{}})
}

func TestSearchModeRoutesWithoutEmbedding(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(response.ErrorMiddleware())
	registerRoutes(r, db, nil, nil, time.Second, nil)
	for _, tc := range []struct {
		mode string
		code string
	}{{"keyword", `"code":0`}, {"vector", `"code":900002`}, {"hybrid", `"code":900002`}, {"bad", `"code":100001`}} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/api/app/memories/search", strings.NewReader(`{"query":"部署","mode":"`+tc.mode+`"}`)))
		if !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("模式 %s 响应错误: %s", tc.mode, w.Body.String())
		}
	}
}

func TestGraphReadRouteWiring(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.Must(uuid.NewV7())
	_ = db.Callback().Query().After("gorm:query").Register("test:graph_read_root", func(d *gorm.DB) {
		if rows, ok := d.Statement.Dest.(*[]memory.Memory); ok {
			*rows = []memory.Memory{{ID: id, Kind: "event", Status: "active"}}
		}
	})
	g := &mainGraphWriter{}
	r := gin.New()
	r.Use(response.ErrorMiddleware())
	registerRoutes(r, db, nil, g, time.Second, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/app/memories/search/links", strings.NewReader(`{"anchor_id":"`+id.String()+`"}`)))
	if !strings.Contains(w.Body.String(), `"code":0`) || g.calls != 2 {
		t.Fatalf("读取未接入图: %s calls=%d", w.Body.String(), g.calls)
	}
}

func TestDomainWriteGraphRouteWiring(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.Must(uuid.NewV7())
	var detail event.Event
	db.Callback().Create().After("gorm:create").Register("test:store", func(d *gorm.DB) {
		if e, ok := d.Statement.Dest.(*event.Event); ok {
			detail = *e
		}
	})
	db.Callback().Query().After("gorm:query").Register("test:read", func(d *gorm.DB) {
		switch v := d.Statement.Dest.(type) {
		case *[]memory.Memory:
			*v = []memory.Memory{{ID: id, Kind: "event", Status: "active"}}
		case *[]event.Event:
			if detail.MemoryID != uuid.Nil {
				*v = []event.Event{detail}
			}
		}
	})
	g := &mainGraphWriter{}
	r := gin.New()
	r.Use(response.ErrorMiddleware())
	registerRoutes(r, db, nil, g, time.Second, testEmbedder{})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/domain/events", strings.NewReader(`{"memory_id":"`+id.String()+`","content":"路由图写"}`)))
	if !strings.Contains(w.Body.String(), `"code":0`) || g.calls != 1 || g.props["content"] != "路由图写" {
		t.Fatalf("domain 未接入对象图编排: %s graph=%+v", w.Body.String(), g)
	}
}

func TestNoDatabaseDoesNotOpenGraph(t *testing.T) {
	client, err := openGraph(context.Background(), nil, config.FalkorDB{Address: "invalid", Graph: "bad name"})
	if err != nil || client != nil {
		t.Fatalf("无 PG 时不应连接图: %v %v", client, err)
	}
}

type testEmbedder struct{}

func (testEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	result := make([][]float32, len(texts))
	for i := range texts {
		result[i] = []float32{1, 2, 3}
	}
	return result, nil
}

func TestMemoryUserAuth(t *testing.T) {
	router := gin.New()
	router.Use(memoryUserAuth("mem-user"))
	for _, path := range []string{"/api/app/channels", "/api/domain/channels"} {
		router.POST(path, func(c *gin.Context) { response.Success(c, "allowed") })
		for _, tc := range []struct {
			headers []string
			code    int
		}{
			{nil, 100006},
			{[]string{"Basic mem-user"}, 100006},
			{[]string{"Bearer mem-service"}, 100006},
			{[]string{"Bearer mem-agent"}, 100006},
			{[]string{"Bearer mem-user", "Bearer mem-user"}, 100006},
			{[]string{"Bearer mem-user"}, 0},
		} {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			for _, value := range tc.headers {
				req.Header.Add("Authorization", value)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			var result response.Response
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || result.Code != tc.code || (result.Data == "allowed") != (tc.code == 0) {
				t.Fatalf("%s 期望业务码 %d，实际 %d %s", path, tc.code, w.Code, w.Body.String())
			}
		}
	}
}

func TestBackendHeartbeat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/services/status" || r.Header.Get("Authorization") != "Bearer mem-test" || r.Method != "POST" {
			t.Error("心跳地址或鉴权错误")
		}
		var body struct {
			Capabilities []string `json:"capabilities"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Capabilities == nil || len(body.Capabilities) != 0 {
			t.Error("记忆服务必须上报空工具列表")
		}
		w.Write([]byte(`{"code":900002}`))
	}))
	defer server.Close()
	if err := heartbeat(context.Background(), server.URL, "mem-test"); err == nil {
		t.Fatal("不能把 HTTP 200 当成业务成功")
	}
}
